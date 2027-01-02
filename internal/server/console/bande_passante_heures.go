// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Précalcul par heure de la page « Bande passante » (SPEC § 146, limite
// connue : 1re ouverture en 24 h / 7 j trop lente sur un grand parc).
//
// Une tâche de fond calcule, pour chaque heure écoulée, le volume reçu et
// envoyé de chaque élément (machine, invité Proxmox, appareil UniFi,
// conteneur Docker) : mêmes expressions que la page, sur [1h], donc sans
// sous-requête (une remise à zéro d'un compteur ne fait plus perdre
// 15 min ou 1 h de trafic). Elle passe 2 min après l'heure pleine (points
// en retard), puis la refait quatre fois en 24 h (repassesBP). Au démarrage,
// elle remplit les heures manquantes des 7 derniers jours, la plus récente
// d'abord (24 h est complète en premier), une heure à la fois avec une pause
// entre deux.
//
// La page, en 24 h et 7 j, additionne ces heures (la première au prorata
// de la part comprise dans la période) et lit directement le reste : la
// partie de l'heure en cours, et les heures pas encore calculées
// (remplissage en cours). Celles-ci sont donc lues comme avant, plus
// lentement, et la page le dit (« calcul en cours : N heures ») : le
// résultat reste juste, il n'est jamais partiel en silence.
//
// Stockage en mémoire seulement (choix du 30/11). Mesures à 1 500 machines
// simulées (7 j de relevés toutes les 30 s) :
//   - SQLite : lire 7 jours de lignes (somme par élément) prenait 0,8 s,
//     plus que l'objectif de la page, et ajoutait ~24 Mo à mirador.db (donc
//     aux sauvegardes) ;
//   - mémoire : ~12 octets par élément et par heure (dictionnaire des noms à
//     part) : 2 700 éléments, 451 000 lignes, ~6 Mo ; quelques centaines de
//     Ko pour le parc actuel (~30 machines) ;
//   - une heure se calcule en ~0,2 s ; les 7 jours en ~36 s de calcul
//     (~1 min 50 s avec les pauses, un tiers de cœur au plus).
//   - les heures refaites : quatre par heure, ~0,8 s de calcul par heure à
//     1 500 machines ; mémoire inchangée.
//
// Prix : tout est recalculé après un redémarrage, en arrière-plan ; pendant
// ce temps la page lit directement les heures manquantes (comme avant).

// Genres d'éléments mesurés.
const (
	genreMachineBP uint8 = iota
	genreInviteBP
	genreUnifiBP
	genreDockerBP
	// genreNomInviteBP : nom d'un invité Proxmox (aucun volume) ;
	// Detail = "type|nom".
	genreNomInviteBP
)

const (
	// delaiHeureBP : une heure est calculée 2 min après sa fin (points en retard).
	delaiHeureBP = 2 * time.Minute
	// attenteDemarrageBP : premier passage après le démarrage. Laisse aux
	// agents le temps de renvoyer les relevés gardés pendant l'arrêt du
	// serveur (sinon les heures de la coupure seraient comptées trop bas).
	attenteDemarrageBP = time.Minute
	// pauseBP : rien à calculer : on regarde de nouveau dans 30 s.
	pauseBP = 30 * time.Second
	// pauseMinBP : entre deux heures du remplissage (au moins). La pause
	// vaut aussi deux fois le temps du calcul : un tiers d'un cœur au plus.
	pauseMinBP = 200 * time.Millisecond
	// pauseErreurBP : après une erreur (lecteur occupé…).
	pauseErreurBP = time.Minute
	// heuresGardeesBP : 7 jours + 1 h (première heure au prorata) + marge :
	// 8 jours.
	heuresGardeesBP = 8 * 24
	// seriesMaxBP : éléments différents gardés au plus (dictionnaire). Le
	// parc de 1 500 machines en a ~3 300 ; ce plafond borne la mémoire si
	// des noms changent sans cesse (conteneurs aux noms aléatoires).
	seriesMaxBP = 100_000
	// tolereeBP : heure calculée en retard normal (la dernière, dans les
	// 10 min après sa fin) : pas signalée « en calcul ».
	tolereeBP = 10 * time.Minute
)

// repassesBP : âges auxquels une heure déjà calculée est refaite. Le serveur
// accepte des points jusqu'à 24 h en retard (agent coupé du réseau qui vide sa
// file) : calculée une seule fois, l'heure de la coupure restait trop basse
// (bug 79). Âges fixes, et non un calcul à chaque point en retard : le coût ne
// dépend pas du nombre de machines en retard.
var repassesBP = []time.Duration{time.Hour, 3 * time.Hour, 8 * time.Hour, 24*time.Hour + delaiHeureBP}

// aRefaireBP : une repasse est-elle passée depuis le dernier calcul ?
func aRefaireBP(h, calculee, t int64) bool {
	for _, r := range repassesBP {
		if le := h + 3600 + int64(r/time.Second); calculee < le && le <= t {
			return true
		}
	}
	return false
}

// serieBP : un élément mesuré. Cle : id de l'invité, nom de l'appareil ou du
// conteneur ("" pour une machine). Detail : type de l'invité, projet Docker.
type serieBP struct {
	Genre                 uint8
	Instance, Cle, Detail string
}

// volumeBP : octets reçus et envoyés par l'élément.
type volumeBP struct{ Recu, Envoye float64 }

// volumesBP : volumes d'une période, par élément (clé sans Detail).
type volumesBP struct {
	vol    map[serieBP]*volumeBP
	detail map[serieBP]string    // Detail le plus récent
	noms   map[serieBP][2]string // invité (genreInviteBP, instance, id) → nom, type
}

func nouveauxVolumesBP() *volumesBP {
	return &volumesBP{vol: map[serieBP]*volumeBP{}, detail: map[serieBP]string{}, noms: map[serieBP][2]string{}}
}

// ajouter : volume d'une série (additionné : plusieurs heures, plusieurs
// morceaux de la période). Appeler dans l'ordre du temps : le Detail et le
// nom gardés sont les plus récents.
func (v *volumesBP) ajouter(s serieBP, recu, envoye float64) {
	if s.Genre == genreNomInviteBP {
		typ, nom, _ := strings.Cut(s.Detail, "|")
		v.noms[serieBP{Genre: genreInviteBP, Instance: s.Instance, Cle: s.Cle}] = [2]string{nom, typ}
		return
	}
	k := s
	k.Detail = ""
	x := v.vol[k]
	if x == nil {
		x = &volumeBP{}
		v.vol[k] = x
	}
	x.Recu += recu
	x.Envoye += envoye
	if s.Detail != "" {
		v.detail[k] = s.Detail
	}
}

// lireVolumesBP : les requêtes de volume de la page (fenêtre PromQL fen :
// « 1h », « 3600s », « 86400s:15m »…) et les noms des invités (fenêtre
// fenNoms), à l'instant t. Chaque valeur est passée à f. Renvoie les
// erreurs (requête annulée exceptée) ; les autres requêtes sont faites.
func lireVolumesBP(ctx context.Context, l *alertes.Lecteur, fen, fenNoms string, t time.Time, f func(s serieBP, recu, envoye float64)) []string {
	var erreurs []string
	lire := func(expr string) []alertes.Echantillon {
		ech, err := l.InstantParc(ctx, expr, t)
		if err != nil {
			if !requeteAnnulee(ctx, err) {
				erreurs = append(erreurs, err.Error())
			}
			return nil
		}
		return ech
	}
	sens := func(e alertes.Echantillon) (float64, float64) {
		if e.Etiquettes.Get("sens") == "recu" {
			return e.Valeur, 0
		}
		return 0, e.Valeur
	}
	// Machines.
	for i, expr := range []string{exprBPMachinesRecu, exprBPMachinesEnvoye} {
		for _, e := range lire(sprintfBP(expr, fen)) {
			inst := e.Etiquettes.Get("instance")
			if !valeurBP(e.Valeur) || inst == "" {
				continue
			}
			s := serieBP{Genre: genreMachineBP, Instance: inst}
			if i == 0 {
				f(s, e.Valeur, 0)
			} else {
				f(s, 0, e.Valeur)
			}
		}
	}
	// Noms des invités, avant leurs volumes (ordre sans importance ici).
	for _, e := range lire(sprintfBP(exprBPInvitesInfo, fenNoms)) {
		inst, id := e.Etiquettes.Get("instance"), e.Etiquettes.Get("id")
		if inst == "" || id == "" {
			continue
		}
		f(serieBP{Genre: genreNomInviteBP, Instance: inst, Cle: id, Detail: e.Etiquettes.Get("type") + "|" + e.Etiquettes.Get("nom")}, 0, 0)
	}
	// VM et conteneurs Proxmox.
	for _, e := range lire(sprintfBP(exprBPInvites, fen)) {
		inst, id := e.Etiquettes.Get("instance"), e.Etiquettes.Get("id")
		if !valeurBP(e.Valeur) || inst == "" || id == "" {
			continue
		}
		r, s := sens(e)
		f(serieBP{Genre: genreInviteBP, Instance: inst, Cle: id, Detail: e.Etiquettes.Get("type")}, r, s)
	}
	// Appareils du LAN (UniFi).
	for _, e := range lire(sprintfBP(exprBPUnifi, fen)) {
		nom := e.Etiquettes.Get("name")
		if !valeurBP(e.Valeur) || nom == "" {
			continue
		}
		r, s := sens(e)
		f(serieBP{Genre: genreUnifiBP, Instance: e.Etiquettes.Get("instance"), Cle: nom}, r, s)
	}
	// Conteneurs Docker.
	for _, e := range lire(sprintfBP(exprBPDocker, fen)) {
		inst, nom := e.Etiquettes.Get("instance"), e.Etiquettes.Get("name")
		if !valeurBP(e.Valeur) || inst == "" || nom == "" {
			continue
		}
		r, s := sens(e)
		f(serieBP{Genre: genreDockerBP, Instance: inst, Cle: nom, Detail: e.Etiquettes.Get("project")}, r, s)
	}
	return erreurs
}

// fenetreBP : fenêtre PromQL pour lire directement d secondes. Jusqu'à 2 h :
// tous les points ; au-delà, sous-requête comme avant le précalcul (un
// point toutes les 15 min jusqu'à 25 h, toutes les heures au-delà).
func fenetreBP(d int64) string {
	switch {
	case d <= 2*3600:
		return fmt.Sprintf("%ds", d)
	case d <= 25*3600:
		return fmt.Sprintf("%ds:15m", d)
	}
	return fmt.Sprintf("%ds:1h", d)
}

// --- Heures gardées en mémoire ------------------------------------------------------

// volHeureBP : un élément dans une heure (12 octets, sans pointeur : le
// ramasse-miettes ne parcourt pas ces tableaux).
type volHeureBP struct {
	serie        uint32 // indice dans heuresBP.series
	recu, envoye float32
}

// heuresBP : volumes par heure, en mémoire.
type heuresBP struct {
	mu      sync.RWMutex
	heures  map[int64][]volHeureBP // début de l'heure (s Unix) → éléments
	series  []serieBP              // dictionnaire : indice → élément
	indices map[serieBP]uint32
	ecartes int // éléments non gardés (dictionnaire plein)
	// calculees : quand chaque heure a été calculée (s Unix), sous le verrou
	// calcul (repasses).
	calculees map[int64]int64

	// calcul : un seul calcul à la fois (tâche de fond, mesures) ; protège
	// aussi les champs du remplissage ci-dessous.
	calcul sync.Mutex
	// État du remplissage (mesures, journal).
	dernierCalcul  time.Duration // temps du dernier calcul d'une heure
	debutRemplir   time.Time     // premier calcul depuis le dernier « à jour »
	heuresRemplies int
	dureeRemplir   time.Duration // durée du dernier remplissage terminé
	dernierePurge  int64
}

// present : l'heure h est calculée.
func (hb *heuresBP) present(h int64) bool {
	hb.mu.RLock()
	defer hb.mu.RUnlock()
	_, ok := hb.heures[h]
	return ok
}

// presentes : pour chaque heure de [h0, h1[ (pas d'une heure), calculée ou non.
func (hb *heuresBP) presentes(h0, h1 int64) []bool {
	hb.mu.RLock()
	defer hb.mu.RUnlock()
	var out []bool
	for h := h0; h < h1; h += 3600 {
		_, ok := hb.heures[h]
		out = append(out, ok)
	}
	return out
}

// enregistrer : volumes de l'heure h (remplace un calcul précédent).
func (hb *heuresBP) enregistrer(h int64, vol map[serieBP]volumeBP) {
	// Ordre stable (dictionnaire identique d'un démarrage à l'autre).
	cles := make([]serieBP, 0, len(vol))
	for s := range vol {
		cles = append(cles, s)
	}
	sort.Slice(cles, func(i, j int) bool { return moinsBP(cles[i], cles[j]) })
	hb.mu.Lock()
	defer hb.mu.Unlock()
	if hb.heures == nil {
		hb.heures = map[int64][]volHeureBP{}
		hb.indices = map[serieBP]uint32{}
	}
	lignes := make([]volHeureBP, 0, len(cles))
	for _, s := range cles {
		i, ok := hb.indices[s]
		if !ok {
			if len(hb.series) >= seriesMaxBP {
				hb.ecartes++
				continue
			}
			i = uint32(len(hb.series)) // #nosec G115 -- borné par seriesMaxBP
			hb.series = append(hb.series, s)
			hb.indices[s] = i
		}
		x := vol[s]
		lignes = append(lignes, volHeureBP{serie: i, recu: float32(x.Recu), envoye: float32(x.Envoye)})
	}
	hb.heures[h] = lignes
}

// moinsBP : ordre des éléments (genre, instance, clé, détail).
func moinsBP(a, b serieBP) bool {
	if a.Genre != b.Genre {
		return a.Genre < b.Genre
	}
	if a.Instance != b.Instance {
		return a.Instance < b.Instance
	}
	if a.Cle != b.Cle {
		return a.Cle < b.Cle
	}
	return a.Detail < b.Detail
}

// ajouterA : ajoute à v les heures données (dans cet ordre), chacune
// multipliée par son coefficient (prorata de la première heure). Une heure
// absente (purgée entre-temps) est sautée. Les noms des machines renommées
// depuis le calcul suivent le nom actuel (anciens : ancien → actuel).
func (hb *heuresBP) ajouterA(v *volumesBP, heures []int64, coefs []float64, anciens map[string]string) {
	hb.mu.RLock()
	defer hb.mu.RUnlock()
	for n, h := range heures {
		c := coefs[n]
		for _, x := range hb.heures[h] {
			s := hb.series[x.serie]
			if a, ok := anciens[s.Instance]; ok {
				s.Instance = a
			}
			v.ajouter(s, c*float64(x.recu), c*float64(x.envoye))
		}
	}
}

// purger : oublie les heures d'avant h, puis refait le dictionnaire (les
// éléments disparus libèrent leur place).
func (hb *heuresBP) purger(h int64) int {
	hb.mu.Lock()
	defer hb.mu.Unlock()
	n := 0
	for x := range hb.heures {
		if x < h {
			delete(hb.heures, x)
			n++
		}
	}
	if n == 0 {
		return 0
	}
	series := make([]serieBP, 0, len(hb.series))
	indices := make(map[serieBP]uint32, len(hb.indices))
	for _, lignes := range hb.heures {
		for i, x := range lignes {
			s := hb.series[x.serie]
			j, ok := indices[s]
			if !ok {
				j = uint32(len(series)) // #nosec G115 -- au plus len(hb.series), borné par seriesMaxBP
				series = append(series, s)
				indices[s] = j
			}
			lignes[i].serie = j
		}
	}
	hb.series, hb.indices, hb.ecartes = series, indices, 0
	return n
}

// EtatBP : état du précalcul (mesures, journal).
type EtatBP struct {
	Heures   int           // heures calculées
	Elements int           // éléments différents (dictionnaire)
	Lignes   int           // lignes gardées (toutes heures)
	Octets   int           // mémoire estimée
	Dernier  time.Duration // temps du calcul de la dernière heure
	Rempli   time.Duration // durée du dernier remplissage terminé
}

// etat : chiffres du précalcul.
func (hb *heuresBP) etat() EtatBP {
	hb.mu.RLock()
	defer hb.mu.RUnlock()
	e := EtatBP{Heures: len(hb.heures), Elements: len(hb.series), Dernier: hb.dernierCalcul, Rempli: hb.dureeRemplir}
	for _, l := range hb.heures {
		e.Lignes += len(l)
		e.Octets += 12*cap(l) + 48 // tableau et entrée de la table
	}
	for _, s := range hb.series {
		// Élément, entrée de l'index (~2 fois la clé) et textes.
		e.Octets += 3*56 + 2*(len(s.Instance)+len(s.Cle)+len(s.Detail))
	}
	return e
}

// EtatBandePassante : état du précalcul de la page Bande passante.
func (c *Console) EtatBandePassante() EtatBP { return c.heuresBP.etat() }

// --- Tâche de fond -----------------------------------------------------------------

// debutHeure : début de l'heure qui contient t (s Unix).
func debutHeure(t time.Time) int64 { return t.Unix() - ((t.Unix()%3600)+3600)%3600 }

// lecteurPrecalculBP : lecteur à part (ses propres places) : le
// remplissage ne retarde pas les pages, et inversement.
func (c *Console) lecteurPrecalculBP() *alertes.Lecteur {
	if c.lecteurBP != nil {
		return c.lecteurBP
	}
	return c.lecteur
}

// BoucleBandePassante : précalcul par heure de la page Bande passante
// (tâche de fond du serveur).
func (c *Console) BoucleBandePassante(ctx context.Context) {
	if c.lecteurPrecalculBP() == nil {
		return
	}
	attente := attenteDemarrageBP
	var derniereErreur time.Time // dernière erreur écrite dans le journal
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(attente):
		}
		fait, duree, err := c.precalculerHeureBP(ctx, c.maintenant())
		switch {
		case err != nil:
			attente = pauseErreurBP
			if ctx.Err() == nil && time.Since(derniereErreur) > 10*time.Minute {
				derniereErreur = time.Now()
				c.journal.Warn("bande passante : précalcul d'une heure impossible, nouvel essai dans 1 min", "erreur", err)
			}
		case fait:
			attente = max(pauseMinBP, 2*duree)
		default:
			attente = pauseBP
		}
	}
}

// precalculerHeureBP : calcule l'heure manquante la plus récente des 7
// derniers jours (une seule ; s'il n'en manque pas, une heure à refaire), et
// purge les heures trop anciennes. fait :
// une heure a été calculée ; duree : temps du calcul.
func (c *Console) precalculerHeureBP(ctx context.Context, t time.Time) (fait bool, duree time.Duration, err error) {
	c.heuresBP.calcul.Lock()
	defer c.heuresBP.calcul.Unlock()
	return c.precalculerHeureBPVerrou(ctx, t)
}

// RecalculerBandePassante : oublie tout et recalcule les 7 derniers jours
// d'un coup, sans pause (mesures du coût du remplissage). heures : heures
// calculées ; duree : temps total.
func (c *Console) RecalculerBandePassante(ctx context.Context) (heures int, duree time.Duration, err error) {
	hb := &c.heuresBP
	hb.calcul.Lock()
	defer hb.calcul.Unlock()
	hb.mu.Lock()
	hb.heures, hb.series, hb.indices, hb.ecartes = nil, nil, nil, 0
	hb.mu.Unlock()
	hb.heuresRemplies, hb.calculees = 0, nil
	debut := time.Now()
	for {
		fait, _, err := c.precalculerHeureBPVerrou(ctx, c.maintenant())
		if err != nil || !fait {
			return heures, time.Since(debut), err
		}
		heures++
	}
}

// precalculerHeureBPVerrou : precalculerHeureBP, verrou calcul déjà pris.
func (c *Console) precalculerHeureBPVerrou(ctx context.Context, t time.Time) (fait bool, duree time.Duration, err error) {
	hb := &c.heuresBP
	l := c.lecteurPrecalculBP()
	if l == nil {
		return false, 0, nil
	}
	actuelle := debutHeure(t)
	if actuelle != hb.dernierePurge {
		hb.dernierePurge = actuelle
		hb.purger(actuelle - heuresGardeesBP*3600)
		for x := range hb.calculees {
			if x < actuelle-heuresGardeesBP*3600 {
				delete(hb.calculees, x)
			}
		}
	}
	derniere := debutHeure(t.Add(-delaiHeureBP)) - 3600 // dernière heure finie depuis 2 min
	premiere := debutHeure(t.Add(-7 * 24 * time.Hour))  // première heure de la période 7 j
	h, repasse := derniere, false
	for ; h >= premiere && hb.present(h); h -= 3600 {
	}
	if h < premiere {
		// Rien ne manque : une heure à refaire (points arrivés en retard) ?
		for h = derniere; h >= premiere && !repasse; h -= 3600 {
			if repasse = aRefaireBP(h, hb.calculees[h], t.Unix()); repasse {
				break
			}
		}
	}
	if h < premiere {
		// À jour : fin d'un remplissage ?
		if hb.heuresRemplies > 1 {
			hb.mu.Lock()
			hb.dureeRemplir = time.Since(hb.debutRemplir)
			hb.mu.Unlock()
			c.journal.Info("bande passante : heures précalculées", "heures", hb.heuresRemplies, "duree", hb.dureeRemplir.Round(time.Millisecond))
		}
		hb.heuresRemplies = 0
		return false, 0, nil
	}
	debut := time.Now()
	if hb.heuresRemplies == 0 && !repasse {
		hb.debutRemplir = debut
	}
	vol := map[serieBP]volumeBP{}
	erreurs := lireVolumesBP(ctx, l, "1h", "1h", time.Unix(h+3600, 0), func(s serieBP, recu, envoye float64) {
		x := vol[s]
		x.Recu += recu
		x.Envoye += envoye
		vol[s] = x
	})
	if ctx.Err() != nil {
		return false, 0, ctx.Err()
	}
	if len(erreurs) > 0 {
		return false, 0, fmt.Errorf("%s", erreurs[0]) // i18n:non
	}
	hb.enregistrer(h, vol)
	if hb.calculees == nil {
		hb.calculees = map[int64]int64{}
	}
	hb.calculees[h] = t.Unix()
	duree = time.Since(debut)
	hb.mu.Lock()
	hb.dernierCalcul = duree
	hb.mu.Unlock()
	if !repasse {
		hb.heuresRemplies++
	}
	return true, duree, nil
}

// --- Lecture par la page -------------------------------------------------------------

// volumesPrecalculesBP : volumes de la période (24 h, 7 j) finissant à t :
// heures précalculées (la première au prorata), plus la lecture directe de
// la fin (heure en cours, et dernières heures pas encore calculées) et du
// trou éventuel (autres heures pas encore calculées, d'un seul bloc).
// calcul : heures pas encore calculées (hors retard normal de la dernière).
func (c *Console) volumesPrecalculesBP(ctx context.Context, p periodeBP, t time.Time) (v *volumesBP, calcul int, erreurs []string) {
	v = nouveauxVolumesBP()
	debut := t.Add(-p.Duree).Unix()
	h0, hFin := debutHeure(time.Unix(debut, 0)), debutHeure(t)
	pres := c.heuresBP.presentes(h0, hFin)
	n := len(pres)
	// Fin : heures manquantes collées à l'heure en cours.
	q := n
	for q > 0 && !pres[q-1] {
		q--
	}
	// Trou : les autres heures manquantes, lues d'un seul bloc (les heures
	// calculées au milieu sont alors laissées de côté).
	premier, dernier := -1, -1
	for i := 0; i < q; i++ {
		if !pres[i] {
			if premier < 0 {
				premier = i
			}
			dernier = i
		}
	}
	for i, ok := range pres {
		if !ok && (i < n-1 || t.Sub(time.Unix(hFin, 0)) >= tolereeBP) {
			calcul++
		}
	}
	coef := func(i int) float64 {
		h := h0 + int64(i)*3600
		if h < debut {
			return float64(h+3600-debut) / 3600
		}
		return 1
	}
	heures := func(de, a int) {
		var hs []int64
		var cs []float64
		for i := de; i < a; i++ {
			if pres[i] {
				hs = append(hs, h0+int64(i)*3600)
				cs = append(cs, coef(i))
			}
		}
		c.heuresBP.ajouterA(v, hs, cs, c.anciensNoms())
	}
	direct := func(a, b int64) {
		a = max(a, debut)
		if b <= a {
			return
		}
		// Noms des invités : au moins sur la dernière heure (peu coûteux).
		erreurs = append(erreurs, lireVolumesBP(ctx, c.lecteur, fenetreBP(b-a), fmt.Sprintf("%ds", max(b-a, 3600)), time.Unix(b, 0), v.ajouter)...)
	}
	if premier < 0 {
		heures(0, q)
	} else {
		heures(0, premier)
		direct(h0+int64(premier)*3600, h0+int64(dernier+1)*3600)
		heures(dernier+1, q)
	}
	direct(h0+int64(q)*3600, t.Unix())
	return v, calcul, erreurs
}
