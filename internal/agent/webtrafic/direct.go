// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/protocole"
)

// Trafic web en direct (SPEC § 219, lot 2). Seulement pendant qu'une page
// Trafic web regarde la machine : chaque requête lue est aussi notée dans
// une « seconde » (compteurs par site, petits classements, 50 lignes au
// plus tirées au hasard), que le direct de l'agent envoie et vide chaque
// seconde. Le reste du temps : un seul test d'un booléen par requête.
//
// Page Requêtes (SPEC § 219.16) : le serveur donne un filtre (FiltrerDirect) ;
// les lignes sont alors choisies parmi celles qui le passent, 200 au plus.

// Bornes d'une seconde (mémoire : quelques centaines de Kio au pire).
const (
	maxSitesSeconde = 100 // sites distincts gardés dans la seconde
	maxClesSeconde  = 500 // entrées par classement dans la seconde
)

// Réglage « Adresses des clients » (SPEC § 219.10).
const (
	AdressesEntieres = ""         // par défaut
	AdressesMasquees = "masquees" // IPv4 sans le dernier nombre, IPv6 en /48
	AdressesAucune   = "aucune"   // ni classement des clients, ni adresse au défilé
)

// Classements de la seconde (ordre des listes de captureDirect).
const (
	listeChemins = iota
	listeClients
	listeLogiciels
	listeMethodes
	listeCodes
	nbListes
)

type compteSeconde struct{ n, e4xx int }

// captureDirect : la seconde en cours.
type captureDirect struct {
	actif atomic.Bool

	mu     sync.Mutex
	vues   int
	sites  map[[2]string]*protocole.DirectWebSite
	listes [nbListes]map[string]*compteSeconde
	lignes []protocole.DirectLigne
	alea   uint64 // tirage des lignes gardées (xorshift)
	// filtre : page Requêtes (nil : 50 lignes au hasard parmi toutes) ;
	// retenues : requêtes de la seconde qui le passent. suivant : filtre
	// demandé par le serveur, pris au début de la seconde suivante (une
	// seconde ne mélange pas deux filtres).
	filtre   *protocole.FiltreDirect
	retenues int
	suivant  atomic.Pointer[protocole.FiltreDirect]
}

func (c *captureDirect) vider() {
	c.vues = 0
	c.sites = map[[2]string]*protocole.DirectWebSite{}
	for i := range c.listes {
		c.listes[i] = map[string]*compteSeconde{}
	}
	c.lignes = c.lignes[:0]
	c.retenues = 0
	c.filtre = c.suivant.Load()
}

// hasard : nombre pseudo-aléatoire (choix des lignes gardées ; rien de secret).
func (c *captureDirect) hasard() uint64 {
	if c.alea == 0 {
		c.alea = uint64(time.Now().UnixNano()) | 1
	}
	c.alea ^= c.alea << 13
	c.alea ^= c.alea >> 7
	c.alea ^= c.alea << 17
	return c.alea
}

// ajouter : une requête lue pendant le direct (sous le verrou de la capture).
func (c *captureDirect) ajouter(r *Requete, serveur string, o *Options, maintenant time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sites == nil {
		c.vider()
	}
	c.vues++
	nom := siteDe(r)
	k := [2]string{nom, serveur}
	s := c.sites[k]
	if s == nil {
		if len(c.sites) >= maxSitesSeconde {
			k = [2]string{SiteAutres, serveur}
			s = c.sites[k]
		}
		if s == nil {
			s = &protocole.DirectWebSite{Site: k[0], Serveur: serveur}
			c.sites[k] = s
		}
	}
	cl := classeDe(r)
	s.Classes[cl]++
	if r.Envoye > 0 {
		s.Envoye += r.Envoye
	}
	if tempsReponse(r) {
		i := sort.SearchFloat64s(seaux[:], r.Duree)
		s.Seaux[min(i, nbCourtes)]++
		if i >= nbCourtes {
			if s.Longs == nil {
				s.Longs = make([]int, protocole.DirectWebNbLongs)
			}
			if i < nbBornes {
				s.Longs[i-nbCourtes]++
			}
		}
	}
	e4xx := 0
	if cl == 2 {
		e4xx = 1
	}
	code := "tcp"
	if !r.TCP {
		code = strconv.Itoa(r.Code)
	}
	c.compter(listeCodes, code, e4xx)
	if m := methodeDirect(r.Methode); m != "" {
		c.compter(listeMethodes, m, e4xx)
	}
	c.compter(listeLogiciels, familleLogiciel(r.Logiciel), e4xx)
	if o.SansDetail {
		return // ni chemins, ni adresses, ni défilé
	}
	chemin := cheminDirect(r.Chemin, o.Masquer)
	if chemin != "" {
		c.compter(listeChemins, chemin, e4xx)
	}
	client := adresseClient(r.IP, o.Adresses)
	if client != "" {
		c.compter(listeClients, client, e4xx)
	}
	duree := r.Duree
	if !tempsReponse(r) {
		duree = -1 // connexion gardée ouverte : ni lente, ni rapide (« plus lent que » l'écarte)
	}
	l := protocole.DirectLigne{T: maintenant.UnixMilli(), Site: nom, Methode: methodeDirect(r.Methode), Chemin: chemin,
		Code: r.Code, Duree: duree, Octets: r.Envoye, Client: client, Logiciel: familleLogiciel(r.Logiciel), Origine: r.Origine}
	if duree >= 0 {
		l.DureeApp = r.DureeApp
	}
	// Échantillon au hasard de taille fixe (« réservoir ») : chaque requête
	// de la seconde a la même chance d'être montrée. Page Requêtes : parmi
	// celles qui passent le filtre seulement, 200 au plus.
	taille, parmi := protocole.DirectWebLignes, c.vues
	if c.filtre != nil {
		if !c.filtre.Accepte(&l) {
			return
		}
		c.retenues++
		taille, parmi = protocole.DirectRequetesLignes, c.retenues
	}
	if len(c.lignes) < taille {
		c.lignes = append(c.lignes, l)
	} else if j := c.hasard() % uint64(parmi); j < uint64(taille) { // #nosec G115 -- parmi > taille > 0 ici
		c.lignes[j] = l
	}
}

func (c *captureDirect) compter(liste int, nom string, e4xx int) {
	m := c.listes[liste]
	x := m[nom]
	if x == nil {
		if len(m) >= maxClesSeconde {
			return // seconde déjà très variée : les suivantes ne sont pas classées
		}
		x = &compteSeconde{}
		m[nom] = x
	}
	x.n++
	x.e4xx += e4xx
}

// relever : la seconde écoulée, puis tout est vidé.
func (c *captureDirect) relever(o *Options) *protocole.DirectWeb {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sites == nil {
		c.vider()
	}
	w := &protocole.DirectWeb{Vues: c.vues, SansDetail: o.SansDetail, SansAdresses: o.Adresses == AdressesAucune}
	if c.filtre != nil {
		w.Requetes, w.Filtre, w.Retenues = true, c.filtre.Texte(), c.retenues
	}
	for _, s := range c.sites {
		w.Sites = append(w.Sites, *s)
	}
	total := func(s *protocole.DirectWebSite) int {
		n := 0
		for _, x := range s.Classes {
			n += x
		}
		return n
	}
	sort.Slice(w.Sites, func(i, j int) bool {
		if a, b := total(&w.Sites[i]), total(&w.Sites[j]); a != b {
			return a > b
		}
		return w.Sites[i].Site+w.Sites[i].Serveur < w.Sites[j].Site+w.Sites[j].Serveur
	})
	// Au-delà de 20 sites : les moins actifs sont additionnés dans
	// « autres » (les totaux du direct restent justes).
	if len(w.Sites) > protocole.DirectWebSites {
		reste := protocole.DirectWebSite{Site: SiteAutres}
		for _, s := range w.Sites[protocole.DirectWebSites-1:] {
			for i, n := range s.Classes {
				reste.Classes[i] += n
			}
			for i, n := range s.Seaux {
				reste.Seaux[i] += n
			}
			if s.Longs != nil && reste.Longs == nil {
				reste.Longs = make([]int, protocole.DirectWebNbLongs)
			}
			for i, n := range s.Longs {
				reste.Longs[i] += n
			}
			reste.Envoye += s.Envoye
		}
		w.Sites = append(w.Sites[:protocole.DirectWebSites-1], reste)
	}
	w.Chemins = premiers(c.listes[listeChemins])
	w.Clients = premiers(c.listes[listeClients])
	w.Logiciels = premiers(c.listes[listeLogiciels])
	w.Methodes = premiers(c.listes[listeMethodes])
	w.Codes = premiers(c.listes[listeCodes])
	if len(c.lignes) > 0 {
		w.Lignes = append([]protocole.DirectLigne(nil), c.lignes...)
		sort.SliceStable(w.Lignes, func(i, j int) bool { return w.Lignes[i].T < w.Lignes[j].T })
	}
	c.vider()
	return w
}

// premiers : les DirectWebListe entrées les plus fréquentes.
func premiers(m map[string]*compteSeconde) []protocole.DirectCompte {
	if len(m) == 0 {
		return nil
	}
	out := make([]protocole.DirectCompte, 0, len(m))
	for nom, x := range m {
		out = append(out, protocole.DirectCompte{Nom: nom, N: x.n, E4xx: x.e4xx})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Nom < out[j].Nom
	})
	if len(out) > protocole.DirectWebListe {
		out = out[:protocole.DirectWebListe]
	}
	return out
}

// ReleverDirect : appelé chaque seconde par le direct de l'agent. actif :
// une page Trafic web regarde ; la capture démarre (rien à envoyer la
// première seconde, incomplète) ou rend la seconde écoulée. Faux : la
// capture s'arrête et la mémoire est rendue.
func (l *Lecteur) ReleverDirect(actif bool) *protocole.DirectWeb {
	if !actif {
		if l.direct.actif.Swap(false) {
			l.direct.mu.Lock()
			l.direct.sites, l.direct.listes, l.direct.lignes = nil, [nbListes]map[string]*compteSeconde{}, nil
			l.direct.mu.Unlock()
		}
		return nil
	}
	if !l.direct.actif.Swap(true) {
		return nil
	}
	return l.direct.relever(&l.opt)
}

// FiltrerDirect : filtre de la page Requêtes (nil : pas de page Requêtes),
// appliqué à partir de la seconde suivante.
func (l *Lecteur) FiltrerDirect(f *protocole.FiltreDirect) {
	if f != nil {
		x := *f
		f = &x // copie : l'appelant peut réutiliser la sienne
	}
	l.direct.suivant.Store(f)
}

// --- Mise en forme -------------------------------------------------------------------

// methodeDirect : méthode HTTP (lettres majuscules, 16 au plus) ; sinon « autre ».
func methodeDirect(m string) string {
	if m == "" || m == "-" {
		return ""
	}
	if len(m) > 16 {
		return "autre"
	}
	for i := 0; i < len(m); i++ {
		if m[i] < 'A' || m[i] > 'Z' {
			return "autre"
		}
	}
	return m
}

// cheminDirect : chemin sans la partie après « ? » (déjà retirée par
// l'analyse), identifiants remplacés par « … » (nombres, UUID, jetons de 16
// caractères et plus avec un chiffre), 200 caractères au plus, puis masqué
// comme les logs (mots de passe, jetons).
func cheminDirect(p string, masquer func(string) string) string {
	if p == "" || p == "-" {
		return ""
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if len(p) > 4*protocole.DirectWebChemin {
		p = p[:4*protocole.DirectWebChemin]
	}
	parties := strings.Split(p, "/")
	for i, s := range parties {
		if identifiant(s) {
			parties[i] = "…"
		}
	}
	p = strings.Join(parties, "/")
	if masquer != nil {
		p = masquer(p)
	}
	if r := []rune(p); len(r) > protocole.DirectWebChemin {
		p = string(r[:protocole.DirectWebChemin-1]) + "…"
	}
	return p
}

// identifiant : morceau de chemin qui change à chaque requête (nombre,
// UUID, jeton) : remplacé pour que les classements regroupent.
func identifiant(s string) bool {
	if s == "" {
		return false
	}
	chiffres, autres := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			chiffres++
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '_' || c == '.' || c == '~' || c == '%' || c == '=':
			autres++
		default:
			return false
		}
	}
	switch {
	case chiffres == len(s): // nombre
		return true
	case len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-': // UUID
		return true
	case len(s) >= 16 && chiffres > 0 && !strings.Contains(s, "."): // jeton (pas un nom de fichier)
		return true
	}
	return false
}

// adresseClient : adresse selon le réglage (masquée par l'agent : une
// adresse masquée ne quitte jamais la machine).
func adresseClient(ip, mode string) string {
	if mode == AdressesAucune || ip == "" || ip == "-" {
		return ""
	}
	a, err := netip.ParseAddr(strings.Trim(ip, "[]"))
	if err != nil {
		return "" // pas une adresse (texte inattendu) : rien n'est envoyé
	}
	a = a.Unmap()
	if mode != AdressesMasquees {
		return a.String()
	}
	if a.Is4() {
		b := a.As4()
		return strconv.Itoa(int(b[0])) + "." + strconv.Itoa(int(b[1])) + "." + strconv.Itoa(int(b[2])) + ".x"
	}
	p, _ := a.Prefix(48)
	return p.String()
}

// robots connus (en minuscules) → nom affiché.
var robots = []struct{ cle, nom string }{
	{"googlebot", "Googlebot"}, {"bingbot", "Bingbot"}, {"applebot", "Applebot"}, {"yandex", "Yandex"},
	{"baiduspider", "Baidu"}, {"duckduckbot", "DuckDuckBot"}, {"ahrefsbot", "AhrefsBot"}, {"semrushbot", "SemrushBot"},
	{"mj12bot", "MJ12bot"}, {"dotbot", "DotBot"}, {"petalbot", "PetalBot"}, {"gptbot", "GPTBot"},
	{"claudebot", "ClaudeBot"}, {"bytespider", "Bytespider"}, {"facebookexternalhit", "Facebook"},
	{"censysinspect", "Censys"}, {"zgrab", "zgrab"}, {"masscan", "masscan"}, {"nmap", "Nmap"},
}

// outils connus (début du User-Agent, en minuscules) → nom affiché.
var outils = []struct{ cle, nom string }{
	{"curl/", "curl"}, {"wget/", "Wget"}, {"python-requests", "Python requests"}, {"python-urllib", "Python urllib"},
	{"python-httpx", "Python httpx"}, {"aiohttp", "Python aiohttp"}, {"go-http-client", "Go"}, {"okhttp", "OkHttp"},
	{"java/", "Java"}, {"node-fetch", "Node.js"}, {"axios", "Node.js axios"}, {"postmanruntime", "Postman"},
	{"uptime-kuma", "Uptime Kuma"}, {"prometheus", "Prometheus"}, {"blackbox", "Prometheus"}, {"mirador", "mirador"},
	{"mozilla/5.0 (compatible; nextcloud", "Nextcloud"}, {"homeassistant", "Home Assistant"},
}

// familleLogiciel : famille du logiciel client, d'après le User-Agent
// (« Firefox », « Chrome mobile », « robot Googlebot », « curl »), 32
// caractères au plus. Le User-Agent complet n'est jamais envoyé.
func familleLogiciel(ua string) string {
	if ua == "" || ua == "-" {
		return "-"
	}
	b := strings.ToLower(ua)
	for _, r := range robots {
		if strings.Contains(b, r.cle) {
			return "robot " + r.nom
		}
	}
	for _, o := range outils {
		if strings.HasPrefix(b, o.cle) || (len(o.cle) > 6 && strings.Contains(b, o.cle)) {
			return o.nom
		}
	}
	if strings.Contains(b, "bot") || strings.Contains(b, "crawler") || strings.Contains(b, "spider") {
		return "robot"
	}
	mobile := ""
	if strings.Contains(b, "mobile") || strings.Contains(b, "android") {
		mobile = " mobile"
	}
	switch {
	case strings.Contains(b, "edg/"):
		return "Edge" + mobile
	case strings.Contains(b, "opr/"):
		return "Opera" + mobile
	case strings.Contains(b, "firefox/"):
		return "Firefox" + mobile
	case strings.Contains(b, "chrome/") || strings.Contains(b, "crios/"):
		return "Chrome" + mobile
	case strings.Contains(b, "safari/"):
		return "Safari" + mobile
	}
	// Autre : premier mot avant « / » ou espace, lettres et chiffres seulement.
	nom := ua
	if i := strings.IndexAny(nom, "/ ;("); i > 0 {
		nom = nom[:i]
	}
	propre := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return -1
	}, nom)
	if propre == "" {
		return "autre"
	}
	if len(propre) > 32 {
		propre = propre[:32]
	}
	return propre
}
