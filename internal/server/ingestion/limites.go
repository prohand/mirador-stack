// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"context"
	"hash/maphash"
	"math"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/stockage"
	essais "mirador-stack/internal/sondes"
)

// --- Limite de débit (seau à jetons) ----------------------------------------------

// Limiteur : un seau à jetons par clé (IP, machine…). Le nombre de clés suivies
// est borné : une avalanche d'adresses ne peut pas épuiser la mémoire.
type Limiteur struct {
	debit, rafale float64 // jetons par seconde, taille du seau
	maxCles       int

	mu    sync.Mutex
	seaux map[string]*seau
}

type seau struct {
	jetons  float64
	dernier int64 // nanosecondes Unix
}

// NouveauLimiteur : debit jetons par seconde, rafale jetons au plus.
func NouveauLimiteur(debit, rafale float64, maxCles int) *Limiteur {
	return &Limiteur{debit: debit, rafale: rafale, maxCles: maxCles, seaux: make(map[string]*seau)}
}

// Regler change le débit et la rafale à chaud (taille du parc, SPEC § 141).
func (l *Limiteur) Regler(debit, rafale float64) {
	l.mu.Lock()
	l.debit, l.rafale = debit, rafale
	l.mu.Unlock()
}

// Prendre retire n jetons pour cette clé. Faux si le seau est vide.
// Le seau peut passer en négatif (lot plus gros que le reste) : la clé
// attend alors d'avoir remboursé avant la requête suivante.
func (l *Limiteur) Prendre(cle string, n float64, maintenant time.Time) bool {
	t := maintenant.UnixNano()
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.seaux[cle]
	if !ok && n == 0 {
		// Simple vérification d'une clé inconnue : seau plein, rien n'est
		// créé (une avalanche d'adresses ne remplit pas la table et ne fait
		// pas refuser les vraies machines, revue du 11/11).
		return true
	}
	if !ok {
		if len(l.seaux) >= l.maxCles {
			l.nettoyer(t)
			if len(l.seaux) >= l.maxCles {
				return false // trop de clés actives : on refuse plutôt que grossir
			}
		}
		s = &seau{jetons: l.rafale, dernier: t}
		l.seaux[cle] = s
	}
	s.jetons = min(l.rafale, s.jetons+float64(t-s.dernier)/1e9*l.debit)
	s.dernier = t
	if s.jetons <= 0 {
		return false
	}
	s.jetons -= n
	return true
}

// Oublier rend à une clé son seau plein (nouveau jeton, élément supprimé).
func (l *Limiteur) Oublier(cle string) {
	l.mu.Lock()
	delete(l.seaux, cle)
	l.mu.Unlock()
}

// Attente : secondes conseillées avant de réessayer (en-tête Retry-After).
func (l *Limiteur) Attente(cle string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.seaux[cle]
	if !ok || s.jetons > 0 || l.debit <= 0 {
		return 1
	}
	return max(1, int(-s.jetons/l.debit)+1)
}

// nettoyer retire les seaux pleins : les recréer donne le même résultat.
func (l *Limiteur) nettoyer(t int64) {
	for cle, s := range l.seaux {
		if s.jetons+float64(t-s.dernier)/1e9*l.debit >= l.rafale {
			delete(l.seaux, cle)
		}
	}
}

// Nettoyer : à appeler de temps en temps pour rendre la mémoire.
func (l *Limiteur) Nettoyer(maintenant time.Time) {
	l.mu.Lock()
	l.nettoyer(maintenant.UnixNano())
	l.mu.Unlock()
}

// --- Quotas et cardinalité des séries --------------------------------------------

// LimitesSeries : nombre de séries actives (vues depuis moins d'Inactivite).
type LimitesSeries struct {
	ParMachine int           // séries par machine
	ParNom     int           // séries d'un même nom de métrique, par machine (cardinalité)
	Total      int           // toutes machines : protège la mémoire du stockage
	Inactivite time.Duration // une série muette depuis plus longtemps ne compte plus
	// OctetsParMachine : octets d'étiquettes (noms + valeurs) des séries
	// actives d'une machine. 0 : pas de plafond (tests).
	OctetsParMachine int
	// Sondes (retour du 12/12, 1 000 sondes) : séries des sondes de
	// services envoyées par les collecteurs (job="sondes", noms
	// mirador_sonde_*), comptées à part, tout le parc : elles ne prennent
	// pas la place des séries du collecteur (5 000) ni du parc. 0 : comptées
	// comme les autres (tests).
	Sondes int
	// Points d'une même série (SPEC § 303) : PointsRafale d'un coup, puis un
	// par seconde. Au-delà, les plus anciens du lot sont écartés. 0 : pas de
	// limite (tests). 32 767 au plus.
	PointsRafale int
}

// SeriesParSonde : séries d'une sonde au plus, en pratique (succès,
// durée, lente, échecs de suite, code HTTP, certificat et son seuil, vieux TLS,
// HSTS, post-quantique, erreur(s) récentes). 8 avant le SPEC § 575 : 1 000
// sondes HTTPS dépassaient déjà le total permis.
const SeriesParSonde = 12

// LimitesSeriesDefaut : un agent produit ~600 à 1 000 séries ; 40 000 au
// total tiennent dans le budget mémoire mesuré (~100 Mo pour 30 000, § 16.1).
//
// Octets d'étiquettes par machine (SPEC § 181 (revue du 10/12)) : le
// nombre de séries ne suffisait pas, une série pouvant être grosse.
// 3 Mio : un agent en a ~150 Kio (1 000 séries × ~150 octets), un
// collecteur chargé ~1 Mio (5 000 séries × ~200 octets). Mesuré : 3 Mio
// d'étiquettes gardent ~6 Mo de tas dans le stockage des métriques.
func LimitesSeriesDefaut() LimitesSeries {
	return LimitesSeries{ParMachine: 5000, ParNom: 2000, Total: 40_000, Inactivite: time.Hour, OctetsParMachine: 3 << 20,
		Sondes: SeriesParSonde * essais.MaxSondes, PointsRafale: PointsRafaleDefaut}
}

// PointsRafaleDefaut : un relevé toutes les 30 s fait 2 880 points par jour ;
// le rattrapage d'une longue coupure (19 h au plus) passe donc largement.
const PointsRafaleDefaut = 10_000

// --- Budgets par machine (SPEC § 303) ---------------------------------------------
//
// Un seau par machine, large : l'usage normal ne le voit jamais. Vide, la
// requête reçoit 429 : l'agent garde son lot et le renvoie plus tard.
const (
	// Points de métriques. Un agent en envoie ~35 par seconde, un collecteur
	// au maximum (5 000 séries et 1 000 sondes toutes les 30 s) ~435. La
	// réserve couvre le rattrapage d'une file pleine (19 h).
	pointsSecondeAgent, pointsReserveAgent           = 500, 5_000_000
	pointsSecondeCollecteur, pointsReserveCollecteur = 1000, 40_000_000
	// Texte des logs : 200 octets par ligne autorisée (187 mesurés sur le
	// parc), réserve de 1 Gio.
	octetsParLigne     = 200
	octetsReserveLogs  = 1 << 30
	logsCollecteurFois = 3 // un collecteur envoie les logs de plusieurs équipements
)

// budget : un limiteur pour les agents, un pour les collecteurs.
type budget struct{ agent, collecteur *Limiteur }

func (b budget) de(m Machine) *Limiteur {
	if m.Type == "collecteur" {
		return b.collecteur
	}
	return b.agent
}

// octetsLignes : texte de logs d'un lot (message et champs).
func octetsLignes(lignes []stockage.Ligne) int {
	n := 0
	for i := range lignes {
		n += len(lignes[i].Msg)
		for k, v := range lignes[i].Champs {
			n += len(k) + len(v)
		}
	}
	return n
}

// Quotas suit les séries actives de chaque machine. Une nouvelle série
// au-delà d'une limite est refusée ; les séries déjà connues passent
// toujours (une étiquette qui explose ne coupe pas les métriques normales).
type Quotas struct {
	lim    LimitesSeries
	graine maphash.Seed // secret des empreintes, tiré au démarrage (empreinteSerie)

	mu       sync.Mutex
	total    int
	sondes   int // séries de sondes (LimitesSeries.Sondes), tout le parc
	machines map[int64]*seriesMachine

	// sondesDe : sondes confiées au collecteur (nil : pas de contrôle).
	// Une série d'une autre sonde compte comme une série ordinaire, et un
	// collecteur n'a que les places de ses sondes (SPEC § 318).
	sondesDe func(machine int64) map[string]bool
}

type seriesMachine struct {
	vues   map[uint64]vue // empreinte de la série → dernier passage
	parNom map[string]int
	octets int // octets d'étiquettes des séries de vues
	sondes int // dont séries de sondes (hors ParMachine, ParNom, octets)
}

type vue struct {
	nom    string // __name__ (chaîne partagée avec parNom)
	t      int64  // secondes Unix
	octets int32  // octets d'étiquettes de la série (≤ quelques Kio)
	sonde  bool   // comptée dans les séries de sondes
	jetons int16  // points encore permis (LimitesSeries.PointsRafale)
}

// permis garde les points permis de la série (les derniers du lot) et
// renvoie le nombre de points écartés. ecoule : secondes depuis le dernier
// passage (un point de plus par seconde).
func (v *vue) permis(s *stockage.Serie, rafale int, ecoule int64) int {
	if rafale <= 0 {
		return 0
	}
	n := int(min(int64(rafale), int64(v.jetons)+max(0, ecoule)))
	trop := max(0, len(s.Points)-n)
	s.Points = s.Points[trop:]
	v.jetons = int16(min(n-len(s.Points), math.MaxInt16)) // #nosec G115 -- borné
	return trop
}

// octetsEtiquettes : noms + valeurs des étiquettes d'une série.
func octetsEtiquettes(s *stockage.Serie) int {
	n := 0
	for _, l := range s.Labels {
		n += len(l.Nom) + len(l.Valeur)
	}
	return n
}

// ReglerTotal change le plafond de séries de tout le parc, à chaud.
func (q *Quotas) ReglerTotal(n int) {
	q.mu.Lock()
	q.lim.Total = n
	q.mu.Unlock()
}

// NouveauxQuotas prépare le suivi des séries.
func NouveauxQuotas(lim LimitesSeries) *Quotas {
	return &Quotas{lim: lim, graine: maphash.MakeSeed(), machines: make(map[int64]*seriesMachine)}
}

func quotasDe(o Options) *Quotas {
	q := NouveauxQuotas(o.Series)
	q.sondesDe = o.SondesDe
	return q
}

// Filtrer garde les séries autorisées (dans le même tableau) et renvoie le
// nombre de séries refusées (machine avec agent).
func (q *Quotas) Filtrer(machine int64, series []stockage.Serie, maintenant time.Time) ([]stockage.Serie, int) {
	return q.FiltrerDe(machine, false, series, maintenant)
}

// serieSonde : série d'une sonde de services du collecteur.
func serieSonde(s *stockage.Serie, nom string) bool {
	return strings.HasPrefix(nom, "mirador_sonde_") && s.Valeur("job") == "sondes"
}

// FiltrerDe : comme Filtrer ; collecteur : ses séries de sondes vont dans
// le plafond à part (LimitesSeries.Sondes). Un agent n'y a pas droit :
// une série « job=sondes » d'agent compte comme les autres.
func (q *Quotas) FiltrerDe(machine int64, collecteur bool, series []stockage.Serie, maintenant time.Time) ([]stockage.Serie, int) {
	gardees, refusees, _ := q.filtrer(machine, collecteur, series, maintenant)
	return gardees, refusees
}

// filtrer : FiltrerDe, avec en plus le nombre de points écartés (séries
// trop serrées, LimitesSeries.PointsRafale).
func (q *Quotas) filtrer(machine int64, collecteur bool, series []stockage.Serie, maintenant time.Time) ([]stockage.Serie, int, int) {
	t := maintenant.Unix()
	siennes, places := map[string]bool(nil), q.lim.Sondes
	if collecteur && q.sondesDe != nil {
		if siennes = q.sondesDe(machine); siennes != nil {
			places = min(places, 2*SeriesParSonde*len(siennes)+100) // marge : messages d'erreur qui changent
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	m := q.machines[machine]
	if m == nil {
		m = &seriesMachine{vues: make(map[uint64]vue), parNom: make(map[string]int)}
		q.machines[machine] = m
	}
	gardees, refusees, trop := series[:0], 0, 0
	garder := func(s stockage.Serie, e uint64, v vue, ecoule int64) {
		trop += v.permis(&s, q.lim.PointsRafale, ecoule)
		m.vues[e] = v
		if len(s.Points) > 0 || q.lim.PointsRafale <= 0 {
			gardees = append(gardees, s)
		}
	}
	rafale := int16(min(q.lim.PointsRafale, math.MaxInt16)) // #nosec G115 -- borné
	for _, s := range series {
		e := empreinteSerie(q.graine, &s)
		if v, ok := m.vues[e]; ok {
			ecoule := t - v.t
			v.t = t
			garder(s, e, v, ecoule)
			continue
		}
		nom := s.Valeur("__name__")
		octets := octetsEtiquettes(&s)
		if collecteur && q.lim.Sondes > 0 && serieSonde(&s, nom) && (siennes == nil || siennes[s.Valeur("sonde")]) {
			if q.sondes >= q.lim.Sondes || m.sondes >= places {
				refusees++
				continue
			}
			m.sondes++
			q.sondes++
			garder(s, e, vue{nom: nom, t: t, sonde: true, jetons: rafale}, 0)
			continue
		}
		if len(m.vues)-m.sondes >= q.lim.ParMachine || m.parNom[nom] >= q.lim.ParNom || q.total >= q.lim.Total ||
			q.lim.OctetsParMachine > 0 && m.octets+octets > q.lim.OctetsParMachine {
			refusees++
			continue
		}
		m.parNom[nom]++
		m.octets += octets
		q.total++
		garder(s, e, vue{nom: nom, t: t, octets: int32(min(octets, 1<<30)), jetons: rafale}, 0) // #nosec G115 -- borné juste avant
	}
	return gardees, refusees, trop
}

// Nettoyer oublie les séries muettes depuis plus que Inactivite.
func (q *Quotas) Nettoyer(maintenant time.Time) {
	limite := maintenant.Add(-q.lim.Inactivite).Unix()
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, m := range q.machines {
		for e, v := range m.vues {
			if v.t < limite && v.sonde {
				delete(m.vues, e)
				m.sondes--
				q.sondes--
				continue
			}
			if v.t < limite {
				delete(m.vues, e)
				if m.parNom[v.nom]--; m.parNom[v.nom] <= 0 {
					delete(m.parNom, v.nom)
				}
				m.octets -= int(v.octets)
				q.total--
			}
		}
		if len(m.vues) == 0 {
			delete(q.machines, id)
		}
	}
}

// Actives renvoie le nombre de séries actives d'une machine (0 = inconnue).
func (q *Quotas) Actives(machine int64) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	if m := q.machines[machine]; m != nil {
		return len(m.vues)
	}
	return 0
}

// empreinteSerie : empreinte 64 bits des étiquettes (triées), avec une graine
// secrète. Deux séries de même empreinte comptent pour une seule dans les
// quotas, mais le stockage garde les deux : sans secret (FNV-1a avant), un
// token volé pouvait préparer des séries de même empreinte et passer tous
// les plafonds. L'empreinte ne sort jamais de la mémoire du processus.
// Séparateurs 0xff et 0xfe : absents des noms (ASCII) et des valeurs (UTF-8).
func empreinteSerie(graine maphash.Seed, s *stockage.Serie) uint64 {
	var h maphash.Hash
	h.SetSeed(graine)
	for _, l := range s.Labels {
		_, _ = h.WriteString(l.Nom)
		_ = h.WriteByte(0xff)
		_, _ = h.WriteString(l.Valeur)
		_ = h.WriteByte(0xfe)
	}
	return h.Sum64()
}

// --- Décalage d'horloge -----------------------------------------------------------

// LimitesHorloge : au-delà de Tolerance, l'horodatage est corrigé ; au-delà
// de Maximum, la requête est refusée (HTTP 400 : l'agent abandonne le lot,
// car des données à une heure fausse fausseraient les alertes).
type LimitesHorloge struct {
	Tolerance, Maximum time.Duration
	// Retard : un point plus ancien est écarté et compté (PointsAnciens).
	// Même valeur que la fenêtre de retard du stockage des métriques
	// (metriques.Options.Retard, 24 h) : au-delà, la base le refuserait de
	// toute façon. La file d'un agent garde ~19 h de lots : rien de légitime
	// n'est perdu.
	Retard time.Duration
}

// LimitesHorlogeDefaut : 30 s tolérées (NTP absent quelques heures),
// 10 min au plus corrigées, points de plus de 24 h écartés.
func LimitesHorlogeDefaut() LimitesHorloge {
	return LimitesHorloge{Tolerance: 30 * time.Second, Maximum: 10 * time.Minute, Retard: 24 * time.Hour}
}

// Decision sur l'horloge d'une requête.
type Decision int

// Décisions possibles.
const (
	HeureBonne   Decision = iota // rien à faire
	HeureCorrige                 // horodatages décalés de -Decalage
	HeureRefuse                  // requête refusée
)

// Juger compare l'heure de l'agent au moment de l'envoi (en-tête
// X-Mirador-Heure) à celle du serveur. Le temps de transport (< 1 s
// d'habitude, compté dans la tolérance) n'est pas retranché.
func (h LimitesHorloge) Juger(heureAgent, maintenant time.Time) (Decision, time.Duration) {
	d := heureAgent.Sub(maintenant)
	a := d
	if a < 0 {
		a = -a
	}
	switch {
	case a < 0:
		// SPEC § 181 (revue du 10/12) : écart de -292 ans (Sub plafonné à
		// la plus petite durée) : son opposé déborde et restait négatif,
		// donc « dans la tolérance ». Refusé.
		return HeureRefuse, d
	case a <= h.Tolerance:
		return HeureBonne, d
	case a <= h.Maximum:
		return HeureCorrige, d
	default:
		return HeureRefuse, d
	}
}

// Places : requêtes servies en même temps, nombre réglable à chaud
// (taille du parc, SPEC § 141).
//
// Places par machine (SPEC § 181 (revue du 10/12)) : en plus du total,
// une machine ne peut tenir qu'une partie des places (maxMachine). Avant,
// un token volé qui envoyait ses corps très lentement tenait 3 des 4
// places de décodage, 30 s chacune.
type Places struct {
	mu        sync.Mutex
	prises, n int

	parMachine map[string]int  // places tenues par chaque machine (ou jeton)
	maxMachine func(n int) int // plafond par machine pour n places (nil : aucun)
	// toutesMethodes : les GET comptent aussi dans le plafond par machine
	// (sinon seulement les POST, qui envoient un corps).
	toutesMethodes bool
	// attenteMachine : attente d'une place de la machine (0 : refus
	// immédiat, 503).
	attenteMachine time.Duration
}

// Prendre : faux si toutes les places sont prises.
func (p *Places) Prendre() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.prises >= p.n {
		return false
	}
	p.prises++
	return true
}

// Rendre une place prise.
func (p *Places) Rendre() {
	p.mu.Lock()
	p.prises--
	p.mu.Unlock()
}

// Regler : nouveau nombre de places (les requêtes en cours finissent).
func (p *Places) Regler(n int) {
	p.mu.Lock()
	p.n = max(1, n)
	p.mu.Unlock()
}

// PrendreMachine : une des places de la machine (plafond maxMachine).
// Faux si elle les tient déjà toutes. À rendre par RendreMachine.
func (p *Places) PrendreMachine(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.maxMachine == nil {
		return true
	}
	if p.parMachine[id] >= p.maxMachine(p.n) {
		return false
	}
	if p.parMachine == nil {
		p.parMachine = make(map[string]int)
	}
	p.parMachine[id]++
	return true
}

// RendreMachine rend une place prise par PrendreMachine.
func (p *Places) RendreMachine(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.maxMachine == nil {
		return
	}
	if p.parMachine[id]--; p.parMachine[id] <= 0 {
		delete(p.parMachine, id) // table vide quand rien n'est en cours
	}
}

// AttendreMachine : comme PrendreMachine, en attendant au plus attente
// qu'une place de la machine se libère (ses métriques et ses logs arrivent
// parfois en même temps : sans attente, l'un des deux recevait 503).
// Vérification toutes les 20 ms : coût négligeable, et seules les
// requêtes d'une machine déjà à son plafond attendent.
func (p *Places) AttendreMachine(ctx context.Context, id string, attente time.Duration) bool {
	fin := time.Now().Add(attente)
	for {
		if p.PrendreMachine(id) {
			return true
		}
		if !time.Now().Before(fin) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// MaxDecodageMachine : places de décodage qu'une machine peut tenir, pour
// n places en tout (SPEC § 181 (revue du 10/12)) : 1 jusqu'à 15 places
// (4 sur un petit parc), puis un huitième, 3 au plus. Un token volé ne
// tient donc qu'une place sur 4 (une sur 8 au plus ensuite) ; un agent
// envoie ses métriques et ses logs l'un après l'autre (courte attente,
// AttendreMachine) au lieu d'en même temps.
func MaxDecodageMachine(n int) int { return max(1, min(3, n/8)) }
