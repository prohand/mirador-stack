// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/protocole"
)

// Classements horaires (SPEC § 219.3, lot 3) : pour chaque site, les
// chemins, clients, logiciels et codes les plus fréquents de l'heure.
// Mémoire bornée quel que soit le trafic : algorithme « Space-Saving »
// (une liste pleine remplace son entrée la plus petite ; une entrée très
// fréquente ne peut pas être perdue). L'heure finie attend d'être envoyée
// au serveur (après le battement, comme les coupures) ; 24 h au plus.
//
// Aussi : réponses 4xx par adresse sur 5 min (alerte TraficWebScan).

// Bornes des classements.
const (
	capChemins   = 100 // entrées suivies par liste et par site
	capClients   = 100
	capLogiciels = 50
	capCodes     = 30
	// maxFinies : envois en attente (10 sites chacun) : 24 h pour 10 sites
	// ou moins, 5 h pour 50 sites ; au-delà (serveur injoignable
	// longtemps), les plus vieux sont perdus. Pire cas mesuré : 120 envois
	// prenaient 8,9 Mio, 24 envois environ 2,5 Mio.
	maxFinies = 24
	// maxFamilles : User-Agent gardés en cache (≈ 100 Ko au plus).
	maxFamilles = 512
	// Balayage : adresses suivies par minute, minutes gardées.
	maxAdressesMinute = 2000
	minutesScan       = 5
)

type entreeSS struct {
	nom     string
	n, e4xx int
	i       int // place dans le tas
}

// listeSS : une liste « Space-Saving » de capacité fixe. Les entrées sont
// rangées en tas (la plus petite en tête) : remplacer la plus petite coûte
// quelques comparaisons, pas un parcours des 100 entrées.
type listeSS struct {
	cap int
	m   map[string]*entreeSS
	tas []*entreeSS
}

func (l *listeSS) ajouter(nom string, e4xx int) {
	if x := l.m[nom]; x != nil {
		x.n++
		x.e4xx += e4xx
		l.descendre(x.i)
		return
	}
	if len(l.tas) < l.cap {
		x := &entreeSS{nom: nom, n: 1, e4xx: e4xx, i: len(l.tas)}
		l.m[nom] = x
		l.tas = append(l.tas, x)
		l.monter(x.i)
		return
	}
	// Pleine : la plus petite cède sa place ; la nouvelle reprend son
	// compte + 1 (surestimation bornée par ce compte : jamais une entrée
	// fréquente oubliée). L'entrée est réutilisée (pas d'allocation).
	x := l.tas[0]
	delete(l.m, x.nom)
	x.nom, x.n, x.e4xx = nom, x.n+1, e4xx
	l.m[nom] = x
	l.descendre(0)
}

// monter, descendre : tas binaire sur n (le plus petit en tête).
func (l *listeSS) monter(i int) {
	for i > 0 {
		p := (i - 1) / 2
		if l.tas[p].n <= l.tas[i].n {
			return
		}
		l.echanger(i, p)
		i = p
	}
}

func (l *listeSS) descendre(i int) {
	for {
		g, d, plus := 2*i+1, 2*i+2, i
		if g < len(l.tas) && l.tas[g].n < l.tas[plus].n {
			plus = g
		}
		if d < len(l.tas) && l.tas[d].n < l.tas[plus].n {
			plus = d
		}
		if plus == i {
			return
		}
		l.echanger(i, plus)
		i = plus
	}
}

func (l *listeSS) echanger(a, b int) {
	l.tas[a], l.tas[b] = l.tas[b], l.tas[a]
	l.tas[a].i, l.tas[b].i = a, b
}

// premiers : les n plus fréquentes.
func (l *listeSS) premiers(n int) []protocole.DirectCompte {
	out := make([]protocole.DirectCompte, 0, len(l.tas))
	for _, x := range l.tas {
		out = append(out, protocole.DirectCompte{Nom: x.nom, N: x.n, E4xx: min(x.e4xx, x.n)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Nom < out[j].Nom
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// heureSite : classements d'un site pendant l'heure.
type heureSite struct {
	requetes                           int
	chemins, clients, logiciels, codes listeSS
}

func nouvelleHeureSite() *heureSite {
	return &heureSite{
		chemins:   listeSS{cap: capChemins, m: map[string]*entreeSS{}},
		clients:   listeSS{cap: capClients, m: map[string]*entreeSS{}},
		logiciels: listeSS{cap: capLogiciels, m: map[string]*entreeSS{}},
		codes:     listeSS{cap: capCodes, m: map[string]*entreeSS{}},
	}
}

// Classements : l'heure en cours et les heures finies à envoyer. Sûr
// entre goroutines.
type Classements struct {
	mu         sync.Mutex
	heure      int64 // début de l'heure en cours (secondes)
	sites      map[[2]string]*heureSite
	finies     []protocole.TraficWebHeure
	scan       [minutesScan]minuteScan
	maintenant func() time.Time
	// familles : User-Agent → famille (les mêmes reviennent sans cesse :
	// la reconnaissance coûte environ 0,5 µs). Vidé au-delà de
	// maxFamilles.
	familles map[string]string
}

// minuteScan : réponses 4xx par adresse pendant une minute.
type minuteScan struct {
	minute int64
	n      map[string]int
}

// NouveauxClassements : classements vides.
func NouveauxClassements() *Classements {
	return &Classements{sites: map[[2]string]*heureSite{}, maintenant: time.Now}
}

// tourner : l'heure a changé : l'heure finie part dans la file (appelé
// verrou pris).
func (c *Classements) tourner(t time.Time) {
	h := t.Unix() - t.Unix()%3600
	if h == c.heure {
		return
	}
	if len(c.sites) > 0 && c.heure > 0 {
		c.finir()
	}
	c.heure = h
	c.sites = map[[2]string]*heureSite{}
}

// finir : l'heure en cours mise en envois de 10 sites (les plus actifs
// d'abord).
func (c *Classements) finir() {
	cles := make([][2]string, 0, len(c.sites))
	for k := range c.sites {
		cles = append(cles, k)
	}
	sort.Slice(cles, func(i, j int) bool {
		a, b := c.sites[cles[i]], c.sites[cles[j]]
		if a.requetes != b.requetes {
			return a.requetes > b.requetes
		}
		return cles[i][0]+cles[i][1] < cles[j][0]+cles[j][1]
	})
	var envoi protocole.TraficWebHeure
	for _, k := range cles {
		s := c.sites[k]
		envoi.Sites = append(envoi.Sites, protocole.TraficWebHeureSite{Site: k[0], Serveur: k[1], Requetes: s.requetes,
			Chemins: s.chemins.premiers(protocole.HeureWebChemins), Clients: s.clients.premiers(protocole.HeureWebClients),
			Logiciels: s.logiciels.premiers(protocole.HeureWebListe), Codes: s.codes.premiers(protocole.HeureWebListe)})
		if len(envoi.Sites) == protocole.HeureWebSites {
			envoi.Heure = c.heure
			c.finies = append(c.finies, envoi)
			envoi = protocole.TraficWebHeure{}
		}
	}
	if len(envoi.Sites) > 0 {
		envoi.Heure = c.heure
		c.finies = append(c.finies, envoi)
	}
	if len(c.finies) > maxFinies {
		c.finies = append([]protocole.TraficWebHeure(nil), c.finies[len(c.finies)-maxFinies:]...)
	}
}

// Ajouter : une requête d'un site (nom tel que compté par minute). o :
// réglages (adresses, masquage) ; l'appelant ne l'appelle pas quand le
// détail est coupé.
func (c *Classements) Ajouter(r *Requete, site, serveur string, o *Options) {
	t := c.maintenant()
	e4xx := 0
	if classeDe(r) == 2 {
		e4xx = 1
	}
	chemin := cheminDirect(r.Chemin, o.Masquer)
	// Adresses non gardées : bloc seulement, pour le pays (le serveur ne
	// le garde pas).
	mode := o.Adresses
	if mode == AdressesAucune {
		mode = AdressesMasquees
	}
	client := adresseClient(r.IP, mode)
	code := "tcp"
	if !r.TCP {
		code = strconv.Itoa(r.Code)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	logiciel, ok := c.familles[r.Logiciel]
	if !ok {
		logiciel = familleLogiciel(r.Logiciel)
		if len(c.familles) >= maxFamilles || c.familles == nil {
			c.familles = make(map[string]string, 64)
		}
		if len(r.Logiciel) <= 512 { // les très longs ne sont pas gardés
			c.familles[strings.Clone(r.Logiciel)] = logiciel // copie : pas la ligne entière
		}
	}
	c.tourner(t)
	k := [2]string{site, serveur}
	s := c.sites[k]
	if s == nil {
		s = nouvelleHeureSite()
		c.sites[k] = s
	}
	s.requetes++
	if chemin != "" {
		s.chemins.ajouter(chemin, e4xx)
	}
	if client != "" {
		s.clients.ajouter(client, e4xx)
	}
	s.logiciels.ajouter(logiciel, e4xx)
	s.codes.ajouter(code, e4xx)
}

// Finies : heures finies en attente d'envoi (copie), de la plus vieille à
// la plus récente. paysSeulement : réglage « adresses non gardées ».
func (c *Classements) Finies(paysSeulement bool) []protocole.TraficWebHeure {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tourner(c.maintenant())
	out := make([]protocole.TraficWebHeure, len(c.finies))
	copy(out, c.finies)
	for i := range out {
		sites := make([]protocole.TraficWebHeureSite, len(out[i].Sites))
		copy(sites, out[i].Sites)
		for j := range sites {
			sites[j].PaysSeulement = paysSeulement
		}
		out[i].Sites = sites
	}
	return out
}

// Recues : ces envois (rendus par Finies) sont arrivés (ou refusés) :
// oubliés.
//
// Revue du 16/12, SPEC § 230.3 : retrait par identité (heure et premier
// site de l'envoi, voir memeEnvoi), plus par position. Pendant l'envoi,
// une heure qui finit peut pousser la plus vieille hors de la file (24 au
// plus) : « les n premières » retirait alors un envoi jamais parti.
func (c *Classements) Recues(envoyees []protocole.TraficWebHeure) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pris := make([]bool, len(envoyees))
	reste := make([]protocole.TraficWebHeure, 0, len(c.finies))
suivante:
	for _, f := range c.finies {
		for i := range envoyees {
			if !pris[i] && memeEnvoi(f, envoyees[i]) {
				pris[i] = true
				continue suivante
			}
		}
		reste = append(reste, f)
	}
	c.finies = reste
}

// memeEnvoi : a et b sont le même envoi : même heure et même premier site
// (un site n'est que dans un envoi de son heure). Les copies de Finies
// diffèrent par PaysSeulement : il n'est pas comparé.
func memeEnvoi(a, b protocole.TraficWebHeure) bool {
	return a.Heure == b.Heure && len(a.Sites) > 0 && len(b.Sites) > 0 &&
		a.Sites[0].Site == b.Sites[0].Site && a.Sites[0].Serveur == b.Sites[0].Serveur
}

// --- Balayage (4xx par adresse) ------------------------------------------------------

// Noter4xx : une réponse 4xx pour cette adresse (adresse brute, gardée en
// mémoire seulement).
func (c *Classements) Noter4xx(ip string) {
	if ip == "" || ip == "-" {
		return
	}
	m := c.maintenant().Unix() / 60
	c.mu.Lock()
	defer c.mu.Unlock()
	b := &c.scan[m%minutesScan]
	if b.minute != m || b.n == nil {
		b.minute, b.n = m, map[string]int{}
	}
	if _, ok := b.n[ip]; !ok {
		if len(b.n) >= maxAdressesMinute {
			return // trop d'adresses différentes : pas un balayage d'une seule adresse
		}
		// Copie : ip est un morceau de la ligne de journal, que la clé
		// gardait en entier en mémoire (jusqu'à 16 Kio par adresse, donc des
		// dizaines de Mio sous un balayage ; revue du 22/12, SPEC § 285).
		ip = strings.Clone(ip)
	}
	b.n[ip]++
}

// CollecterScan : mirador_web_4xx_adresse_max{adresse} : le plus grand
// nombre de réponses 4xx reçues par une même adresse sur les 5 dernières
// minutes ; adresse selon le réglage (« - » : non gardée).
func (c *Classements) CollecterScan(b *metrics.Batch, mode string) {
	m := c.maintenant().Unix() / 60
	c.mu.Lock()
	somme := map[string]int{}
	for i := range c.scan {
		x := &c.scan[i]
		if x.n == nil || m-x.minute >= minutesScan {
			continue
		}
		for ip, n := range x.n {
			somme[ip] += n
		}
	}
	c.mu.Unlock()
	pire, n := "", 0
	for ip, v := range somme {
		if v > n || (v == n && ip < pire) {
			pire, n = ip, v
		}
	}
	adresse := ""
	if n > 0 {
		adresse = adresseClient(pire, mode)
		if adresse == "" {
			adresse = "-"
		}
	}
	b.Add("mirador_web_4xx_adresse_max", float64(n), metrics.L("adresse", adresse))
}
