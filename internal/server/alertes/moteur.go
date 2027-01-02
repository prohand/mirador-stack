// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/storage"

	"mirador-stack/internal/server/gabarit"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/texte"
)

// États d'une alerte.
const (
	EnAttente = "en_attente" // condition vraie, durée « pour » pas encore atteinte
	Active    = "active"     // en alerte
	Resolue   = "resolue"
)

// Alerte : une alerte (règle + étiquettes de la série).
type Alerte struct {
	ID                        int64
	Regle                     string
	Etiquettes                labels.Labels // dont alertname et severity
	Gravite                   string
	Etat                      string
	Debut                     time.Time // condition vraie depuis
	ActiveLe                  time.Time
	Fin                       time.Time
	ValeurDebut               float64
	ValeurMax                 float64
	Valeur                    float64
	Resume                    string
	Description               string
	AcquitteeLe               time.Time
	AcquitteeJusqua           time.Time // fin de la prise en charge (zéro : jusqu'à la fin), SPEC § 30
	AcquitteePar, Commentaire string
	// AbsenteDepuis : la machine de l'alerte n'envoie plus rien depuis
	// cette heure ; l'alerte reste ouverte (SPEC § 46). Zéro : données à jour.
	AbsenteDepuis time.Time
	// AvecProcedure : la règle a un « Que faire » (montré sur la page de
	// l'alerte, signalé d'une ligne dans le message). Non stocké.
	AvecProcedure bool
	// SansValeur : règle oui/non (ExprOuiNon) : sa valeur (0 ou 1) n'est
	// pas écrite dans les messages (SPEC § 224.10). Non stocké.
	SansValeur bool
	// AuDessus : la condition est « au-dessus d'un seuil » (« > », « >= ») :
	// ValeurMax est alors le pire moment, écrit dans le message de fin
	// (SPEC § 224.15). Non stocké.
	AuDessus bool

	vueLe   time.Time // dernière évaluation où la condition était vraie
	aEcrire bool      // état changé depuis la dernière écriture en base
	// relue : relue en base au démarrage, pas encore revue par la règle.
	relue bool
	// muetteLe : dernière fois où la machine a été vue muette (alerte en
	// attente d'une règle longue, voir AttenteLongue).
	muetteLe time.Time
	// serie : étiquettes de la série, sans celles de la règle. Sert à
	// retrouver l'alerte en cours quand la gravité ou les étiquettes de la
	// règle changent (alias de etatRegle).
	serie labels.Labels
}

// Machine : nom de l'équipement (instance, sinon host, sinon src_ip), comme
// le modèle Telegram actuel.
func (a *Alerte) Machine() string {
	for _, n := range []string{"instance", "host", "src_ip"} {
		if v := a.Etiquettes.Get(n); v != "" {
			return v
		}
	}
	return ""
}

// Evenement : changement à notifier.
type Evenement struct {
	Type   string // "debut" (passée en alerte) ou "fin" (résolue)
	Alerte Alerte // copie
}

// Recepteur : reçoit les changements après chaque évaluation (notifications,
// partie 3). Appelé hors de tout verrou du moteur ; ne doit pas bloquer.
type Recepteur interface {
	Recevoir(evs []Evenement)
}

// SerieSeuilModele : seuils des modèles de surveillance, écrits par le serveur
// pour chaque machine (SPEC § 24.2).
const SerieSeuilModele = "mirador_modele_parametre"

// Options du moteur.
type Options struct {
	DB         *sql.DB
	Donnees    storage.Queryable // base brute des métriques
	Journal    *slog.Logger
	Maintenant func() time.Time
	Recepteur  Recepteur
	// Délai après le démarrage pendant lequel aucune alerte ne passe en
	// alerte (les agents vident leur file d'attente) : 3 min par défaut.
	Grace time.Duration
	// Limites de chaque évaluation (protection mémoire et CPU).
	MaxPoints int           // points chargés en même temps : 1 000 000 par défaut (~16 Mo)
	Delai     time.Duration // 10 s par défaut
	// Remplacees : règles qu'un modèle de surveillance remplace (SPEC § 24.2)
	// pour les machines qui le portent. Elles sont évaluées avec
	// « unless on (instance) mirador_machine_regle_remplacee{regle="…"} ».
	Remplacees func(regle string) bool
	// DerniereDonnee : heure des dernières données reçues d'une machine
	// (étiquette instance) ; false si la machine est inconnue. Sert à
	// « si les données disparaissent » (SPEC § 46). nil : rien n'est gardé.
	DerniereDonnee func(instance string) (time.Time, bool)
	// Sondes : sondes actives (page Sondes), par nom. Une série dont
	// l'étiquette « sonde » n'y est plus, ou dont l'instance, le type ou la
	// cible ne sont plus ceux de la sonde, est ignorée : l'alerte d'une
	// sonde supprimée, en pause ou changée se ferme tout de suite (voir
	// sondes.go). nil : pas de tri.
	Sondes func(ctx context.Context) (map[string]SondeConnue, error)
	// Machines : noms des machines du parc (tous statuts), plus celui du
	// serveur (« mirador-server »). Une série dont l'étiquette « instance »
	// n'y est plus est ignorée : les alertes d'une machine supprimée ou
	// renommée se ferment tout de suite (voir machines.go). nil : pas de tri.
	Machines func(ctx context.Context) (map[string]bool, error)
	// MesureServeur : mesure écrite par le serveur lui-même (jamais
	// signalée « sans mesure », voir aveugles.go). nil : aucune.
	MesureServeur func(nom string) bool
}

// SilenceMin : sans aucune donnée depuis ce temps, une machine est muette
// (deux relevés manqués au rythme le plus lent, 1 min, et une marge ;
// revue du 19/12, SPEC § 245 : 90 s avant, trop court pour un agent réglé
// à 1 min).
const SilenceMin = 150 * time.Second

// Attente longue et machine éteinte (revue du 25/12). « Mises à jour de
// sécurité en attente depuis 72 h » ne sonnait jamais pour un PC éteint
// chaque nuit : la mesure disparaissait avec lui et le compte repartait de
// zéro chaque matin. Pour les règles dont le « pour » est d'au moins
// AttenteLongue, l'attente est gardée quand c'est la machine entière qui se
// tait (jamais quand la mesure disparaît alors que la machine parle), pendant
// SilenceAttente au plus. L'alerte n'est jamais ouverte pendant le silence :
// il faut une mesure revenue, et toujours vraie. Les règles courtes ne
// changent pas.
const (
	AttenteLongue  = 12 * time.Hour
	SilenceAttente = 24 * time.Hour // au-delà (week-end, vacances) : le compte repart
	// RetourAttente : temps laissé à la machine revenue pour refaire la
	// mesure (l'agent recalcule les mises à jour, avec un essai 15 min plus
	// tard si apt est occupé).
	RetourAttente = time.Hour
)

// etatRegle : une règle chargée et son état d'évaluation.
type etatRegle struct {
	def    Regle
	expr   parser.Expr
	resume *gabarit.Gabarit
	descr  *gabarit.Gabarit
	ouiNon bool // ExprOuiNon(def.Expr), calculé à la compilation
	dessus bool // ExprAuDessus(def.Expr)
	// retour : expression de retour (marge de retour, SPEC § 224.11),
	// vide sans marge.
	retour   string
	decalage time.Duration // étale les évaluations dans l'intervalle
	// intervalle : rythme réel d'évaluation, celui de la règle sauf pour les
	// règles à longue fenêtre et longue attente (intervalleEffectif).
	intervalle time.Duration
	prochain   time.Time
	alertes    map[uint64]*Alerte
	// alias : empreinte calculée avec la règle actuelle → empreinte d'une
	// alerte en cours ouverte avant un changement de gravité ou
	// d'étiquettes. Elle garde les siennes jusqu'à sa fin, sans fausse fin
	// ni nouveau début (revue du 17/12, SPEC § 232).
	alias map[uint64]uint64
	// sauf : machines (étiquette instance), « groupe:X » et « site:X »
	// exclus de la règle (SPEC § 202) ; avecCibles : un groupe ou un site.
	sauf       map[string]bool
	avecCibles bool

	// Santé (affichée par la commande regles, métriques internes).
	derniere     time.Time
	duree        time.Duration
	tempsTotal   time.Duration // somme des évaluations depuis le chargement (coût moyen, SPEC § 222)
	resultats    int
	erreur       string
	nbErreurs    uint64
	nbEvaluation uint64
}

// SanteRegle : état d'évaluation d'une règle.
type SanteRegle struct {
	Nom, Groupe, Erreur string
	Active              bool
	Derniere            time.Time
	Duree               time.Duration // temps de la dernière évaluation
	// Intervalle : rythme réel d'évaluation (plus long que celui de la règle
	// pour une règle à longue fenêtre, SPEC § 222).
	Intervalle           time.Duration
	TempsTotal           time.Duration // somme des évaluations (moyenne = TempsTotal / Evaluations)
	Resultats            int
	Evaluations, Erreurs uint64
	EnAlerte, EnAttente  int
}

// Moteur : évalue les règles et tient l'état des alertes.
type Moteur struct {
	opt    Options
	moteur *promql.Engine
	debut  time.Time

	mu         sync.Mutex
	regles     map[string]*etatRegle
	generation int64
	resolues   []*Alerte // résolues depuis la dernière écriture (historique)
	// historique : alertes écrites depuis le dernier compte (plafond.go).
	historique map[cleHistorique]int
	derniereOK time.Time     // dernière évaluation complète sans erreur de stockage
	cumul      time.Duration // temps passé à évaluer depuis le démarrage
	// reveil : panne vue par un agent (SPEC § 98) : toutes les règles sont
	// évaluées tout de suite (au plus une fois toutes les 5 s).
	reveil     chan struct{}
	reveilleLe time.Time
	// reveilDiffere : un réveil arrivé moins de 5 s après le précédent est
	// repoussé (et non plus perdu) : « Vérifier maintenant » depuis la page
	// Alertes (SPEC § 184) ne doit pas attendre le rythme de la règle.
	reveilDiffere bool
	// evalueLe : fin de la dernière évaluation de toutes les règles
	// (nanosecondes), lue sans verrou par l'interface (SPEC § 184).
	evalueLe atomic.Int64
	// sondes : sondes qui existent, relues toutes les 10 s et à chaque
	// changement (SondesChangees). nil : inconnues, rien n'est trié.
	sondes map[string]SondeConnue
	// machines : noms du parc, relus toutes les 10 s et à chaque
	// changement (MachinesChangees). nil : inconnus, rien n'est trié.
	machines map[string]bool
	// reconnues : alertes fermées à la main (reconnues.go), et jusqu'à quand
	// leur série, encore lisible, ne doit pas les rouvrir.
	reconnues map[string]time.Time
	// partis : noms sortis du parc depuis le démarrage (machine supprimée
	// ou renommée), pour que l'interface les cache tout de suite (§ 160).
	partis map[string]bool
	// cibles : site et groupe de chaque machine (« site:X », « groupe:Y »),
	// pour les exclusions par groupe ou site (SPEC § 202) ; relus toutes
	// les 10 s, seulement si une règle en a. Remplacée d'un bloc.
	cibles map[string][]string
	// parc : copie de machines et partis pour l'interface, lue SANS le
	// verrou du moteur (correctif 0.6.49). Le moteur garde son verrou en
	// attendant la base (ecrire) ; l'interface lit cette liste au milieu de
	// ses lectures de métriques, parfois base occupée : prendre le verrou
	// ici bloquait tout (interface figée en 0.6.48).
	parc atomic.Pointer[copieParc]
	// aveugles : règles sans mesure, gardées 10 min (SPEC § 276).
	aveugles cacheAveugles
}

// copieParc : noms du parc et noms sortis du parc, jamais modifiés après
// publication.
type copieParc struct{ machines, partis map[string]bool }

// Nouveau crée le moteur, charge les règles et les alertes en cours.
func Nouveau(ctx context.Context, opt Options) (*Moteur, error) {
	if opt.Journal == nil {
		opt.Journal = slog.New(slog.DiscardHandler)
	}
	if opt.Maintenant == nil {
		opt.Maintenant = heuresure.Maintenant
	}
	if opt.Grace == 0 {
		opt.Grace = 3 * time.Minute
	}
	if opt.MaxPoints <= 0 {
		opt.MaxPoints = 1_000_000
	}
	if opt.Delai <= 0 {
		opt.Delai = 10 * time.Second
	}
	m := &Moteur{opt: opt, debut: opt.Maintenant(), regles: map[string]*etatRegle{}, generation: -1, reveil: make(chan struct{}, 1)}
	m.moteur = promql.NewEngine(promql.EngineOpts{
		Logger:        opt.Journal.With("composant", "promql"),
		MaxSamples:    opt.MaxPoints,
		Timeout:       opt.Delai,
		LookbackDelta: Rattrapage,
		Parser:        analyseur, // fonctions permises + lag
	})
	if err := m.Recharger(ctx); err != nil {
		return nil, err
	}
	m.chargerSondes(ctx)
	m.chargerMachines(ctx)
	if err := m.restaurer(ctx); err != nil {
		return nil, fmt.Errorf("alertes en cours : %w", err)
	}
	return m, nil
}

// --- Chargement des règles ---------------------------------------------------------

// Recharger relit les règles si elles ont changé (compteur « regles »).
// Une règle retirée ou désactivée : ses alertes sont résolues.
func (m *Moteur) Recharger(ctx context.Context) error {
	gen, err := LireGeneration(ctx, m.opt.DB, "regles")
	if err != nil {
		return err
	}
	m.mu.Lock()
	inchange := gen == m.generation
	m.mu.Unlock()
	if inchange {
		return nil
	}
	defs, err := ListerRegles(ctx, m.opt.DB)
	if err != nil {
		return err
	}
	// Machines exclues (SPEC § 202) : une liste illisible est journalisée
	// et ignorée (les alertes continuent plutôt que de se taire).
	sauf, err := LireSauf(ctx, m.opt.DB)
	if err != nil {
		m.opt.Journal.Error("machines exclues des règles illisibles", "erreur", err)
		sauf = nil
	}
	maintenant := m.opt.Maintenant()
	var evs []Evenement
	m.mu.Lock()
	vues := map[string]bool{}
	for _, d := range defs {
		if !d.Active {
			continue
		}
		e, err := d.Valider()
		if err != nil { // vérifiée à l'enregistrement : ne devrait pas arriver
			m.opt.Journal.Error("règle illisible ignorée", "regle", d.Nom, "erreur", err)
			continue
		}
		vues[d.Nom] = true
		r := m.regles[d.Nom]
		if r == nil {
			r = &etatRegle{alertes: map[uint64]*Alerte{}}
			m.regles[d.Nom] = r
		}
		r.def, r.expr = d, e
		r.sauf, r.avecCibles = nil, avecCibles(sauf[d.Nom])
		for _, inst := range sauf[d.Nom] {
			if r.sauf == nil {
				r.sauf = map[string]bool{}
			}
			r.sauf[inst] = true
		}
		r.resume, _ = compilerModele(d.Resume)
		r.descr, _ = compilerModele(d.Description)
		r.ouiNon = ExprOuiNon(d.Expr)
		r.dessus = ExprAuDessus(d.Expr)
		r.retour = ""
		if d.MargeRetour > 0 {
			r.retour, _ = ExprRetour(d.Expr, d.MargeRetour) // validée à l'enregistrement
		}
		r.intervalle = intervalleEffectif(d, e)
		r.decalage = decalage(d.Nom, r.intervalle)
		r.prochain = prochaine(maintenant, r.intervalle, r.decalage)
		// Gravité ou étiquettes changées : les alertes en cours gardent les
		// leurs jusqu'à leur fin (pas de fausse fin + nouveau début).
		r.recalerAlias()
	}
	for nom, r := range m.regles {
		if vues[nom] {
			continue
		}
		for k, a := range r.alertes {
			if a.Etat == Active {
				evs = append(evs, m.resoudre(a, maintenant))
			} else {
				m.resolues = append(m.resolues, a) // en attente : ligne effacée
				a.Etat = ""
			}
			delete(r.alertes, k)
		}
		delete(m.regles, nom)
	}
	m.generation = gen
	m.mu.Unlock()
	m.chargerCibles(ctx) // exclusion par groupe ou site ajoutée : tout de suite
	m.ecrire(ctx)
	m.envoyer(evs)
	m.opt.Journal.Info("règles d'alerte chargées", "actives", len(vues), "total", len(defs))
	return nil
}

// --- Règles à longue fenêtre évaluées moins souvent (SPEC § 222) -------------
// Mesure du VPS (15/12) : règles d'alerte 2,2 % d'un cœur, ramasse-miettes
// 2,5 %. Sur le banc, trois règles relues chaque minute sur 12 h à 7 jours
// de données font 41 % du temps des règles (et de la mémoire allouée).
// Une telle règle qui attend déjà longtemps avant d'alerter (« pendant »)
// ne gagne rien à être relue chaque minute : elle l'est au plus toutes les
// 5 min, et jamais plus lentement qu'un sixième de son attente (retard
// ajouté ≤ ~17 % de l'attente déjà prévue). Les règles rapides à longue
// fenêtre (machine muette avec lag(…[1d]), pic comparé à la moyenne de 7 j
// sans attente) ne sont pas touchées : leur attente est courte.
//
// Suite (SPEC § 237, 18/12) : le ramasse-miettes restait à 2,8 % sur le VPS.
// Sur le banc, trois règles de services systemd (ServiceSystemdEnEchec,
// ServiceRedemarreEnBoucle, ServiceAutomatiqueArrete) font 62 % de la
// mémoire allouée par les règles : elles lisent une série par service et
// par machine (10 000 sur le banc) toutes les 30 s, alors que l'agent ne
// renvoie l'état des services que chaque minute (redémarrages et « activé
// mais arrêté » toutes les 5 min) et qu'elles attendent 5 à 10 min avant
// d'alerter. Toute règle qui attend 5 min ou plus est donc relue au plus
// toutes les minutes, et au plus lentement toutes les 2 min (un sixième de
// son attente entre les deux). Retard ajouté : 30 s à 1 min 30 au pire,
// sur une attente de 5 min et plus.
const (
	fenetreLongue     = 6 * time.Hour    // fenêtre lue à partir de laquelle on allonge
	attenteLongueMin  = 15 * time.Minute // attente minimale de la règle pour allonger
	intervalleLongMax = 5 * time.Minute  // rythme le plus lent imposé

	attenteMoyenneMin  = 5 * time.Minute // § 237 : attente à partir de laquelle on allonge
	intervalleMoyenMin = time.Minute     // rythme des données des agents
	intervalleMoyenMax = 2 * time.Minute // rythme le plus lent imposé (fenêtre courte)
)

// intervalleEffectif : rythme d'évaluation d'une règle (voir ci-dessus).
// Un intervalle choisi plus long par l'utilisateur est gardé.
func intervalleEffectif(d Regle, e parser.Expr) time.Duration {
	iv := time.Duration(d.Intervalle)
	pour := time.Duration(d.Pour)
	if pour < attenteMoyenneMin {
		return iv // règle rapide : rythme choisi
	}
	sixieme := (pour / 6).Truncate(30 * time.Second)
	if pour >= attenteLongueMin && plusGrandeFenetre(e) >= fenetreLongue {
		return max(iv, min(intervalleLongMax, sixieme)) // § 222
	}
	return max(iv, min(intervalleMoyenMax, max(intervalleMoyenMin, sixieme))) // § 237
}

// plusGrandeFenetre : plus longue fenêtre lue par l'expression ([7d],
// sous-requêtes ; le décalage « offset » ne compte pas).
func plusGrandeFenetre(e parser.Expr) time.Duration {
	var plus time.Duration
	parser.Inspect(e, func(n parser.Node, _ []parser.Node) error {
		switch x := n.(type) {
		case *parser.MatrixSelector:
			plus = max(plus, x.Range)
		case *parser.SubqueryExpr:
			plus = max(plus, x.Range)
		}
		return nil
	})
	return plus
}

// decalage : position fixe de la règle dans son intervalle (d'après son nom),
// pour ne pas évaluer toutes les règles à la même seconde.
func decalage(nom string, iv time.Duration) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(nom))
	n := int64(iv / time.Second)
	if n <= 0 {
		return 0
	}
	return time.Duration(int64(h.Sum32())%n) * time.Second
}

// prochaine évaluation après t, alignée sur l'intervalle + décalage.
func prochaine(t time.Time, iv, dec time.Duration) time.Time {
	p := t.Truncate(iv).Add(dec)
	for !p.After(t) {
		p = p.Add(iv)
	}
	return p
}

// restaurer relit les alertes en cours (redémarrage du serveur) : pas de
// nouvelle notification, « depuis » conservé, durée « pour » continuée.
func (m *Moteur) restaurer(ctx context.Context) error {
	rows, err := m.opt.DB.QueryContext(ctx, `SELECT id, regle, etiquettes, gravite, etat, debut, active_le,
		valeur_debut, valeur_max, valeur, resume, description, acquittee_le, acquittee_par, commentaire
		FROM alertes WHERE etat != 'resolue'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	m.mu.Lock()
	defer m.mu.Unlock()
	var orphelines []*Alerte
	for rows.Next() {
		var a Alerte
		var etq string
		var debut, activeLe, ackLe int64
		if err := rows.Scan(&a.ID, &a.Regle, &etq, &a.Gravite, &a.Etat, &debut, &activeLe,
			&a.ValeurDebut, &a.ValeurMax, &a.Valeur, &a.Resume, &a.Description, &ackLe, &a.AcquitteePar, &a.Commentaire); err != nil {
			return err
		}
		a.Valeur, a.ValeurDebut, a.ValeurMax = Fini(a.Valeur), Fini(a.ValeurDebut), Fini(a.ValeurMax)
		a.Etiquettes = etiquettesJSON(etq)
		a.Debut, a.ActiveLe, a.AcquitteeLe = depuisMs(debut), depuisMs(activeLe), depuisMs(ackLe)
		a.vueLe = m.opt.Maintenant()
		a.relue, a.muetteLe = true, a.vueLe
		r := m.regles[a.Regle]
		if r == nil { // règle retirée pendant l'arrêt
			orphelines = append(orphelines, &a)
			continue
		}
		a.serie = serieDe(a.Etiquettes, &r.def)
		// Revue du 19/12, SPEC § 245 : avant, ces indicateurs restaient
		// faux après un redémarrage jusqu'à la prochaine évaluation vraie
		// (jamais pour une alerte d'une machine muette) : lien « Que
		// faire » absent, valeur 0/1 affichée, flèche du seuil fausse.
		r.indicateurs(&a)
		r.alertes[empreinte(a.Etiquettes)] = &a
	}
	for _, r := range m.regles {
		r.recalerAlias() // règle changée pendant l'arrêt
	}
	if err := rows.Err(); err != nil {
		return err
	}
	maintenant := m.opt.Maintenant()
	for _, a := range orphelines {
		if a.Etat == Active {
			m.resoudre(a, maintenant) // pas de notification : règle déjà retirée
		} else {
			a.Etat = ""
			m.resolues = append(m.resolues, a)
		}
	}
	return nil
}

func depuisMs(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

func versMs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// --- Évaluation -----------------------------------------------------------------------

// Boucle évalue chaque règle à son rythme et recharge les règles quand elles
// changent (vérifié toutes les 10 s). Rend la main quand ctx est annulé.
func (m *Moteur) Boucle(ctx context.Context) {
	verif := time.NewTicker(10 * time.Second)
	defer verif.Stop()
	for {
		attente := max(0, m.prochaineEcheance().Sub(m.opt.Maintenant()))
		// Heure du serveur douteuse et personne pour trancher : le parc
		// entier paraîtrait muet. On juge dès qu'on sait (SPEC § 625).
		indecise := heuresure.Indecise()
		if indecise {
			attente = 5 * time.Second
		}
		minuterie := time.NewTimer(attente)
		select {
		case <-ctx.Done():
			minuterie.Stop()
			return
		case <-verif.C:
			minuterie.Stop()
			if err := m.Recharger(ctx); err != nil {
				m.opt.Journal.Error("rechargement des règles", "erreur", err)
			}
			// Sondes ou machines changées par un autre chemin que l'interface.
			sondes, machines := m.chargerSondes(ctx), m.chargerMachines(ctx)
			m.chargerCibles(ctx) // groupe ou site d'une machine changé
			if sondes || machines {
				m.fermerRetirees(ctx)
			}
			if !indecise && m.heureReculee(m.opt.Maintenant()) {
				m.EvaluerDues(ctx, m.opt.Maintenant())
			}
		case <-minuterie.C:
			if !indecise {
				m.EvaluerDues(ctx, m.opt.Maintenant())
			}
		case <-m.reveil:
			minuterie.Stop()
			if !indecise {
				m.evaluerAuReveil(ctx, m.opt.Maintenant())
			}
		}
	}
}

// Reveiller : une panne vient d'être vue par un agent (SPEC § 98) : les
// règles sont évaluées dès que possible, sans attendre leur rythme.
func (m *Moteur) Reveiller() {
	select {
	case m.reveil <- struct{}{}:
	default: // déjà demandé
	}
}

// evaluerAuReveil : toutes les règles, maintenant (au plus une fois toutes
// les 5 s : une rafale de pannes ne fait pas tourner le moteur en boucle).
func (m *Moteur) evaluerAuReveil(ctx context.Context, t time.Time) {
	m.mu.Lock()
	if ecart := t.Sub(m.reveilleLe); ecart < 5*time.Second {
		// Trop tôt : évaluation repoussée à la fin des 5 s (une seule en
		// attente), pour ne pas perdre un relevé arrivé entre-temps.
		if !m.reveilDiffere {
			m.reveilDiffere = true
			time.AfterFunc(5*time.Second-ecart, func() {
				m.mu.Lock()
				m.reveilDiffere = false
				m.mu.Unlock()
				m.Reveiller()
			})
		}
		m.mu.Unlock()
		return
	}
	m.reveilleLe = t
	m.mu.Unlock()
	_, toutesOK := m.evaluerToutes(ctx, t)
	// Règles évaluées à l'instant : leur prochain contrôle à leur rythme est
	// repoussé d'au moins une demi-période. Sinon la page Alertes, rechargée
	// après « Vérifier », annonçait « prochain contrôle dans 13 s » juste
	// après le contrôle, et la règle était relue pour rien (bogue du 17/12).
	// On reste sur la grille de la règle (décalage gardé) : le compte à
	// rebours du navigateur reste juste, les règles restent étalées.
	m.mu.Lock()
	for _, r := range m.regles {
		if p := prochaine(t.Add(r.intervalle/2), r.intervalle, r.decalage); p.After(r.prochain) {
			r.prochain = p
		}
	}
	if toutesOK {
		m.derniereOK = t // évaluation complète : compte pour le heartbeat
	}
	m.mu.Unlock()
}

// EvalueLe : fin de la dernière évaluation de toutes les règles (réveil),
// zéro si aucune depuis le démarrage. Sert à « Vérifier maintenant » : le
// résultat n'est montré qu'une fois les règles évaluées sur le relevé reçu.
func (m *Moteur) EvalueLe() time.Time {
	if n := m.evalueLe.Load(); n > 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

// ProchainControle : heure de la prochaine évaluation de la règle à son
// rythme (zéro si la règle n'est pas chargée). Affiché sur la page
// Alertes (« prochain contrôle dans 42 s », SPEC § 184).
// L'intervalle permet à la page de continuer le compte à rebours seule.
func (m *Moteur) ProchainControle(regle string) (time.Time, time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.regles[regle]; ok {
		return r.prochain, r.intervalle
	}
	return time.Time{}, 0
}

func (m *Moteur) prochaineEcheance() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.opt.Maintenant().Add(10 * time.Second)
	for _, r := range m.regles {
		if r.prochain.Before(p) {
			p = r.prochain
		}
	}
	return p
}

// heureReculee : toutes les échéances sont trop loin pour leur rythme,
// l'horloge du serveur a été remise en arrière (voir EvaluerDues).
func (m *Moteur) heureReculee(t time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.regles {
		if r.prochain.After(t.Add(2*r.intervalle + time.Second)) {
			return true
		}
	}
	return false
}

// EvaluerDues évalue les règles arrivées à échéance à l'instant t, écrit les
// changements en une transaction et les transmet au récepteur.
func (m *Moteur) EvaluerDues(ctx context.Context, t time.Time) {
	// Échéance, intervalle et nom lus sous le verrou : Recharger peut les
	// changer pendant l'évaluation (accès concurrent vu par -race le 26/11).
	type due struct {
		r          *etatRegle
		nom        string
		prochain   time.Time
		intervalle time.Duration
	}
	m.mu.Lock()
	var dues []due
	// Heure remise en arrière (horloge en avance au démarrage, puis corrigée) :
	// les échéances étaient prévues dans l'heure d'avant, et plus aucune règle
	// n'était évaluée pendant toute la durée de l'écart (SPEC § 625).
	if m.debut.After(t) {
		m.debut = t
	}
	for _, r := range m.regles {
		if r.prochain.After(t.Add(2*r.intervalle + time.Second)) {
			r.prochain = t
		}
		if !r.prochain.After(t) {
			dues = append(dues, due{r, r.def.Nom, r.prochain, r.intervalle})
		}
	}
	m.mu.Unlock()
	sort.Slice(dues, func(i, j int) bool { return dues[i].nom < dues[j].nom })
	var evs []Evenement
	toutesOK := true
	for _, d := range dues {
		r, ts := d.r, d.prochain
		if ts.Before(t.Add(-d.intervalle)) {
			ts = t // retard (serveur suspendu) : on évalue maintenant, sans rattrapage
		}
		e, ok := m.evaluer(ctx, r, ts)
		evs = append(evs, e...)
		toutesOK = toutesOK && ok
		m.mu.Lock()
		r.prochain = prochaine(t, d.intervalle, r.decalage)
		m.mu.Unlock()
	}
	if len(dues) > 0 && toutesOK {
		m.mu.Lock()
		m.derniereOK = t
		m.mu.Unlock()
	}
	m.ecrire(ctx)
	m.envoyer(evs)
}

// EvaluerTout évalue toutes les règles à l'instant t (tests, commande « essai »).
func (m *Moteur) EvaluerTout(ctx context.Context, t time.Time) []Evenement {
	evs, _ := m.evaluerToutes(ctx, t)
	return evs
}

// evaluerToutes : comme EvaluerTout, et dit si toutes les règles ont été
// évaluées sans erreur de stockage.
func (m *Moteur) evaluerToutes(ctx context.Context, t time.Time) ([]Evenement, bool) {
	m.mu.Lock()
	type une struct {
		r   *etatRegle
		nom string
	}
	var toutes []une
	for _, r := range m.regles {
		toutes = append(toutes, une{r, r.def.Nom})
	}
	m.mu.Unlock()
	sort.Slice(toutes, func(i, j int) bool { return toutes[i].nom < toutes[j].nom })
	var evs []Evenement
	toutesOK := true
	for _, x := range toutes {
		e, ok := m.evaluer(ctx, x.r, t)
		evs = append(evs, e...)
		toutesOK = toutesOK && ok
	}
	m.ecrire(ctx)
	m.envoyer(evs)
	m.evalueLe.Store(m.opt.Maintenant().UnixNano())
	return evs, toutesOK
}

// resultat : une série renvoyée par l'expression.
type resultat struct {
	etq    labels.Labels
	valeur float64
}

// requete exécute l'expression d'une règle à l'instant ts.
func (m *Moteur) requete(ctx context.Context, expr string, ts time.Time) ([]resultat, error) {
	q, err := m.moteur.NewInstantQuery(ctx, m.opt.Donnees, nil, expr, ts)
	if err != nil {
		return nil, err
	}
	defer q.Close()
	res := q.Exec(ctx)
	if res.Err != nil {
		return nil, res.Err
	}
	switch v := res.Value.(type) {
	case promql.Vector:
		out := make([]resultat, 0, len(v))
		for _, s := range v {
			if s.H != nil || math.IsNaN(s.F) {
				// Histogrammes natifs : non utilisés. NaN (« pas un nombre »)
				// = pas de mesure : « != 0 » est vrai pour un NaN, et la base
				// refuse cette valeur. Une seule machine qui en envoyait
				// empêchait d'enregistrer TOUTES les alertes (SPEC § 274).
				continue
			}
			out = append(out, resultat{etq: s.Metric, valeur: fini(s.F)})
		}
		return out, nil
	case promql.Scalar:
		// Une expression scalaire ne filtre rien : une seule alerte, sans étiquette.
		if math.IsNaN(v.V) {
			return nil, nil
		}
		return []resultat{{etq: labels.EmptyLabels(), valeur: fini(v.V)}}, nil
	}
	return nil, fmt.Errorf("résultat de type %s inattendu", res.Value.Type())
}

// fini : l'infini (une division par zéro) devient le plus grand nombre : il
// passe les mêmes seuils, et s'écrit en JSON (webhook, file d'attente).
func fini(v float64) float64 { return max(-math.MaxFloat64, min(v, math.MaxFloat64)) }

// Fini : la même, et 0 pour « pas un nombre » (alerte relue d'une base ou
// d'une file écrite par une version d'avant, message fait à la main).
func Fini(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return fini(v)
}

// evaluer : une règle, à l'instant ts. Renvoie les changements à notifier et
// false si le stockage a échoué.
func (m *Moteur) evaluer(ctx context.Context, r *etatRegle, ts time.Time) ([]Evenement, bool) {
	t0 := time.Now()
	// Définition copiée sous le verrou : la requête tourne sans lui, et
	// Recharger peut remplacer r.def et r.expr pendant ce temps.
	m.mu.Lock()
	def, expr, sauf, cibles := r.def, r.expr, r.sauf, m.cibles
	exprRetour := ""
	if r.retour != "" && r.aDesActives() {
		exprRetour = r.retour
	}
	m.mu.Unlock()
	res, err := m.requete(ctx, m.exprEvaluee(&def), ts)
	// Marge de retour (SPEC § 224.11) : séries encore au-delà du seuil de
	// retour ; elles gardent ouvertes leurs alertes déjà actives.
	var resRetour []resultat
	if err == nil && exprRetour != "" {
		dr := def
		dr.Expr = exprRetour
		resRetour, err = m.requete(ctx, m.exprEvaluee(&dr), ts)
	}
	// « Ouvrir » (SPEC § 46) : machines qui avaient des données pour cette
	// règle peu avant. Requête faite seulement pour ces règles (rares).
	var recentes []string
	var errRecentes error
	if err == nil && def.Absence == AbsenceOuvrir && m.opt.DerniereDonnee != nil {
		// Erreur (délai, limite de points) : écrite au journal et dans la
		// santé de la règle, mais la règle est évaluée quand même (revue du
		// 19/12, SPEC § 245 : avant, toute l'évaluation tombait et plus
		// aucune alerte de la règle ne s'ouvrait ni ne se fermait). Seules
		// les alertes « données absentes » attendent le passage suivant.
		recentes, errRecentes = m.machinesRecentes(ctx, &def, expr, ts)
	}
	duree := time.Since(t0)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.regles[def.Nom] != r {
		// Règle retirée pendant la requête (Recharger appelé par la page des
		// exclusions, en parallèle de la boucle) : ses alertes sont déjà
		// fermées ; en ajouter une ici la laissait orpheline, jamais écrite
		// ni fermée (revue du 17/12, SPEC § 232).
		return nil, true
	}
	r.derniere, r.duree = ts, duree
	r.tempsTotal += duree
	r.nbEvaluation++
	m.cumul += duree
	if err != nil {
		r.nbErreurs++
		if r.erreur != err.Error() { // journal sans répétition
			m.opt.Journal.Warn("évaluation d'une règle", "regle", r.def.Nom, "erreur", err)
		}
		r.erreur = err.Error()
		// Erreur : on garde l'état tel quel (ni début, ni fin sur une panne).
		// Seules les pannes du stockage ou les délais dépassés comptent pour le
		// heartbeat : une règle mal écrite ne doit pas le couper.
		var es promql.ErrStorage
		var ed promql.ErrQueryTimeout
		return nil, !errors.As(err, &es) && !errors.As(err, &ed) && !errors.Is(err, context.DeadlineExceeded)
	}
	avant := r.erreur
	r.erreur = ""
	r.resultats = len(res)
	if errRecentes != nil {
		r.nbErreurs++
		r.erreur = errRecentes.Error()
		if avant != r.erreur { // journal sans répétition
			m.opt.Journal.Warn("évaluation d'une règle", "regle", r.def.Nom, "erreur", errRecentes)
		}
	}

	var evs []Evenement
	vues := make(map[uint64]bool, len(res))
	enGrace := ts.Before(m.debut.Add(m.opt.Grace))
	places := r.nouveauPlafond() // SPEC § 308
	for _, x := range res {
		etq := etiquettesAlerte(x.etq, &r.def)
		if exclue(etq.Get("instance"), sauf, cibles) {
			continue // machine exclue de la règle (SPEC § 202) : son alerte se ferme
		}
		if m.retiree(etq) {
			// Sonde supprimée (dernière valeur lisible 5 min) ou machine
			// supprimée / renommée (AgentMuet lit 24 h) : ignorée.
			continue
		}
		if m.dejaReconnue(r.def.Nom, serieDe(etq, &r.def), ts) {
			continue // « C'est moi » : sa série s'efface (SPEC § 606)
		}
		h := r.cle(empreinte(etq))
		if vues[h] {
			continue // deux séries donnent les mêmes étiquettes : une seule alerte
		}
		vues[h] = true
		a := r.alertes[h]
		if a == nil {
			if !places.accepter(etq) {
				continue
			}
			a = &Alerte{Regle: r.def.Nom, Etiquettes: etq, Gravite: r.def.Gravite, Etat: EnAttente,
				Debut: ts, ValeurMax: x.valeur, aEcrire: true, serie: serieDe(etq, &r.def)}
			r.alertes[h] = a
		}
		a.Valeur, a.vueLe, a.AbsenteDepuis, a.relue, a.muetteLe = x.valeur, ts, time.Time{}, false, time.Time{}
		if x.valeur > a.ValeurMax || math.IsNaN(a.ValeurMax) {
			a.ValeurMax = x.valeur
		}
		if a.Etat == EnAttente && ts.Sub(a.Debut) >= time.Duration(r.def.Pour) && !enGrace {
			a.Etat, a.ActiveLe, a.ValeurDebut = Active, ts, x.valeur
			m.textes(r, a)
			a.aEcrire = true
			evs = append(evs, Evenement{Type: "debut", Alerte: *a})
			continue
		}
		if a.Etat == Active {
			m.textes(r, a)
		}
	}
	if places != nil {
		for e := range places.refusees {
			etq := etiquettesPlafond(e, &r.def)
			h := empreinte(etq)
			vues[h] = true
			a := r.alertes[h]
			if a == nil {
				a = &Alerte{Regle: r.def.Nom, Etiquettes: etq, Gravite: r.def.Gravite, Etat: Active, Debut: ts, ActiveLe: ts,
					Valeur: maxOuvertes, ValeurDebut: maxOuvertes, ValeurMax: maxOuvertes, aEcrire: true, serie: serieDe(etq, &r.def),
					Resume: resumePlafond(e, r.def.Nom)}
				r.alertes[h] = a
				evs = append(evs, Evenement{Type: "debut", Alerte: *a})
			}
			a.vueLe, a.AbsenteDepuis = ts, time.Time{}
		}
	}
	for _, x := range resRetour {
		etq := etiquettesAlerte(x.etq, &r.def)
		h := r.cle(empreinte(etq))
		a := r.alertes[h]
		if vues[h] || a == nil || a.Etat != Active || exclue(etq.Get("instance"), sauf, cibles) || m.retiree(etq) {
			continue
		}
		vues[h] = true // pas encore revenue sous le seuil de retour
		a.Valeur, a.vueLe, a.AbsenteDepuis = x.valeur, ts, time.Time{}
		if x.valeur > a.ValeurMax || math.IsNaN(a.ValeurMax) {
			a.ValeurMax = x.valeur
		}
		m.textes(r, a)
	}
	for h, a := range r.alertes {
		if vues[h] {
			continue
		}
		// Sonde ou machine supprimée (ou renommée) : fin tout de suite, sans
		// « garder » ni attente du retour des données (elles ne reviendront pas).
		// Pareil pour une machine que la règle ne surveille plus (« sauf ») :
		// muette, son alerte restait ouverte (revue du 22/12, SPEC § 285).
		retiree := m.retiree(a.Etiquettes) || exclue(a.Etiquettes.Get("instance"), sauf, cibles)
		if a.Etat == Active && !retiree && ts.Sub(a.vueLe) < time.Duration(r.def.Garder) {
			continue // « garder » : encore active un moment
		}
		// Si les données disparaissent (SPEC § 46) : la série a disparu parce
		// que la machine n'envoie plus rien ; l'alerte reste ouverte tant que
		// rien ne revient (sauf réglage « fermer »).
		if a.Etat == Active && !retiree && r.def.Absence != AbsenceFermer {
			if derniere, muette := m.muette(a.Etiquettes.Get("instance"), ts); muette {
				if a.AbsenteDepuis.IsZero() {
					a.AbsenteDepuis = derniere
				}
				continue
			}
		}
		// Série écrite par le serveur lui-même, juste après son démarrage :
		// elle n'est pas encore revenue. Sans cela, l'alerte se fermait puis
		// repartait (deux messages) à chaque arrêt de plus de 5 minutes.
		// Pareil pour une règle de modèle, comparée à un seuil que le serveur
		// écrit chaque minute : après un arrêt, ou quand une nouvelle version
		// de Mirador apporte ce seuil (SPEC § 587).
		if a.Etat == Active && !retiree && (r.def.Absence == AbsenceFermer || strings.Contains(r.def.Expr, SerieSeuilModele)) && a.relue && enGrace {
			continue
		}
		if a.Etat == EnAttente && !retiree && m.attendre(&r.def, a, ts) {
			continue
		}
		if a.Etat == Active {
			evs = append(evs, m.resoudre(a, ts))
		} else {
			a.Etat = ""
			m.resolues = append(m.resolues, a) // en attente puis disparue : effacée
		}
		delete(r.alertes, h)
	}
	// « Ouvrir » : une alerte pour chaque machine muette depuis le délai
	// réglé, qui avait des données pour cette règle juste avant.
	if !enGrace {
		apres := r.def.apresAbsence()
		for _, inst := range recentes {
			derniere, muette := m.muette(inst, ts)
			if exclue(inst, sauf, cibles) || !muette || ts.Sub(derniere) < apres || r.instanceEnAlerte(inst) {
				continue
			}
			etq := etiquettesAlerte(labels.FromStrings("instance", inst), &r.def)
			a := &Alerte{Regle: r.def.Nom, Etiquettes: etq, Gravite: r.def.Gravite, Etat: Active,
				Debut: derniere, ActiveLe: ts, Valeur: 0, ValeurDebut: 0, ValeurMax: 0,
				AbsenteDepuis: derniere, vueLe: ts, aEcrire: true, serie: serieDe(etq, &r.def),
				// Traduit à l'affichage (catalogue : « %s : données
				// absentes (règle %s) », revue du 19/12, SPEC § 245).
				Resume: inst + " : données absentes (règle " + r.def.Nom + ")"}
			r.alertes[empreinte(etq)] = a
			evs = append(evs, Evenement{Type: "debut", Alerte: *a})
		}
	}
	return evs, true
}

// muette : la machine n'envoie plus rien depuis au moins SilenceMin.
// Renvoie l'heure de ses dernières données. Machine inconnue (supprimée,
// pas d'étiquette instance) : jamais muette, l'alerte suit sa série.
func (m *Moteur) muette(instance string, ts time.Time) (time.Time, bool) {
	if instance == "" || m.opt.DerniereDonnee == nil {
		return time.Time{}, false
	}
	t, ok := m.opt.DerniereDonnee(instance)
	if !ok || t.IsZero() {
		return time.Time{}, false
	}
	return t, ts.Sub(t) >= SilenceMin
}

// attendre (sous verrou) : une alerte en attente dont la mesure a disparu
// garde-t-elle son compte ? Voir AttenteLongue.
func (m *Moteur) attendre(def *Regle, a *Alerte, ts time.Time) bool {
	if time.Duration(def.Pour) < AttenteLongue {
		return false
	}
	if derniere, muette := m.muette(a.Etiquettes.Get("instance"), ts); muette {
		a.muetteLe = ts
		return ts.Sub(derniere) <= SilenceAttente
	}
	return !a.muetteLe.IsZero() && ts.Sub(a.muetteLe) < RetourAttente
}

// instanceEnAlerte (sous verrou) : une alerte de la règle porte déjà cette machine.
func (r *etatRegle) instanceEnAlerte(instance string) bool {
	for _, a := range r.alertes {
		if a.Etiquettes.Get("instance") == instance {
			return true
		}
	}
	return false
}

// machinesRecentes : machines qui ont envoyé une des métriques lues par la
// règle pendant le délai d'absence + 30 min avant ts. Une alerte « données
// absentes » n'est ouverte que pour elles : une machine qui n'a jamais eu
// ces métriques n'est pas concernée.
//
// Revue du 19/12, SPEC § 245 : chaque sélecteur de la règle est repris
// avec ses filtres (avant : le nom seul, donc toutes les séries de la
// métrique sur 40 min, assez pour dépasser la limite de points), et un
// nom donné par une expression régulière reste une expression régulière
// (avant : échappé, il ne trouvait rien).
func (m *Moteur) machinesRecentes(ctx context.Context, def *Regle, e parser.Expr, ts time.Time) ([]string, error) {
	sels := selecteursLus(e)
	if len(sels) == 0 {
		return nil, nil
	}
	fenetre := model.Duration(def.apresAbsence() + 30*time.Minute)
	parts := make([]string, len(sels))
	for i, sel := range sels {
		parts[i] = fmt.Sprintf(`group by (instance) (present_over_time(%s[%s]))`, sel, fenetre)
	}
	res, err := m.requete(ctx, strings.Join(parts, " or "), ts)
	if err != nil {
		return nil, fmt.Errorf("machines ayant des données : %w", err)
	}
	out := make([]string, 0, len(res))
	for _, x := range res {
		if v := x.etq.Get("instance"); v != "" {
			out = append(out, v)
		}
	}
	return out, nil
}

// serieDe : étiquettes de la série d'une alerte (sans alertname, severity
// ni les étiquettes de la règle r). Une étiquette de la série masquée par
// une étiquette de la règle est perdue : sans effet sur l'empreinte, la
// règle la remet.
func serieDe(etq labels.Labels, r *Regle) labels.Labels {
	b := labels.NewBuilder(etq)
	b.Del("alertname", "severity")
	for k := range r.Etiquettes {
		b.Del(k)
	}
	return b.Labels()
}

// cle (sous verrou) : clé de r.alertes pour une empreinte calculée avec la
// règle actuelle (l'alerte d'avant un changement de la règle, s'il y en a une).
func (r *etatRegle) cle(h uint64) uint64 {
	if _, ok := r.alertes[h]; !ok {
		if ancienne, ok := r.alias[h]; ok {
			if _, ok := r.alertes[ancienne]; ok {
				return ancienne
			}
		}
	}
	return h
}

// recalerAlias (sous verrou) : alias des alertes en cours dont les
// étiquettes ne sont plus celles que donnerait la règle actuelle.
func (r *etatRegle) recalerAlias() {
	r.alias = nil
	for h, a := range r.alertes {
		if nh := empreinte(etiquettesAlerte(a.serie, &r.def)); nh != h {
			if r.alias == nil {
				r.alias = map[uint64]uint64{}
			}
			r.alias[nh] = h
		}
	}
}

// etiquettesAlerte : étiquettes de la série sans __name__, + celles de la
// règle, + alertname et severity (comme vmalert).
func etiquettesAlerte(serie labels.Labels, r *Regle) labels.Labels {
	b := labels.NewBuilder(serie)
	b.Del(string(model.MetricNameLabel))
	for k, v := range r.Etiquettes {
		b.Set(k, v)
	}
	b.Set("alertname", r.Nom)
	b.Set("severity", r.Gravite)
	return b.Labels()
}

func (m *Moteur) textes(r *etatRegle, a *Alerte) {
	// Textes montrés à tous les comptes et envoyés : adresses sans secret
	// (SPEC § 304). Les étiquettes de l'alerte, elles, restent entières.
	mp := EtiquettesMontrees(a.Etiquettes).Map()
	for k, v := range mp {
		mp[k] = texte.Ligne(v, 0) // une étiquette ne fait pas une ligne de plus (SPEC § 320)
	}
	a.Resume = remplir(r.resume, r.def.Resume, mp, a.Valeur)
	a.Description = remplir(r.descr, r.def.Description, mp, a.Valeur)
	r.indicateurs(a)
}

// indicateurs : ce que la règle dit de ses alertes (« Que faire », valeur
// oui/non, seuil au-dessus). Aussi au redémarrage (restaurer), où les
// textes gardés en base ne sont pas recalculés.
func (r *etatRegle) indicateurs(a *Alerte) {
	a.AvecProcedure = r.def.Procedure != ""
	a.SansValeur = r.ouiNon
	a.AuDessus = r.dessus
}

// resoudre (sous verrou) : fin d'une alerte active.
func (m *Moteur) resoudre(a *Alerte, t time.Time) Evenement {
	a.Etat, a.Fin = Resolue, t
	m.resolues = append(m.resolues, a)
	return Evenement{Type: "fin", Alerte: *a}
}

func (m *Moteur) envoyer(evs []Evenement) {
	m.mu.Lock()
	r := m.opt.Recepteur
	m.mu.Unlock()
	if len(evs) > 0 && r != nil {
		r.Recevoir(evs)
	}
}

// DefinirRecepteur branche le récepteur après la création (l'aiguillage des
// notifications a besoin du moteur pour être créé).
func (m *Moteur) DefinirRecepteur(r Recepteur) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opt.Recepteur = r
}

// --- Écriture en base ------------------------------------------------------------

// ecrire enregistre en une transaction : nouvelles alertes (en attente ou
// actives), passages en alerte, fins, effacements. Les alertes dont l'état
// n'a pas changé ne sont pas réécrites (une écriture par changement d'état).
// En cas d'échec, rien n'est perdu en mémoire : nouvel essai au tour suivant.
func (m *Moteur) ecrire(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var aEcrire []*Alerte
	for _, r := range m.regles {
		for _, a := range r.alertes {
			if a.aEcrire {
				aEcrire = append(aEcrire, a)
			}
		}
	}
	if len(aEcrire) == 0 && len(m.resolues) == 0 {
		return
	}
	nouveaux := map[*Alerte]int64{} // identifiants donnés par la base, posés après Commit
	err := func() error {
		tx, err := m.opt.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback() //nolint:errcheck // sans effet après Commit
		for _, a := range m.resolues {
			switch {
			case a.Etat == "" && a.ID > 0: // en attente puis disparue
				_, err = tx.ExecContext(ctx, `DELETE FROM alertes WHERE id = ?`, a.ID)
			case a.Etat == Resolue && a.ID > 0:
				err = m.mettreAJour(ctx, tx, a)
			case a.Etat == Resolue: // jamais écrite (échec d'écriture précédent)
				_, err = m.inserer(ctx, tx, a)
			}
			if err != nil {
				return err
			}
		}
		for _, a := range aEcrire {
			if a.ID > 0 {
				if err := m.mettreAJour(ctx, tx, a); err != nil {
					return err
				}
				continue
			}
			id, err := m.inserer(ctx, tx, a)
			if err != nil {
				return err
			}
			nouveaux[a] = id
		}
		return tx.Commit()
	}()
	if err != nil {
		m.opt.Journal.Error("écriture des alertes", "erreur", err)
		return
	}
	inserees := make([]*Alerte, 0, len(nouveaux))
	for _, a := range aEcrire {
		a.aEcrire = false
		if id, ok := nouveaux[a]; ok {
			a.ID = id
			inserees = append(inserees, a)
		}
	}
	m.resolues = m.resolues[:0]
	if err := m.limiterHistorique(ctx, inserees); err != nil {
		m.opt.Journal.Warn("historique des alertes", "erreur", err)
	}
}

func (m *Moteur) mettreAJour(ctx context.Context, tx *sql.Tx, a *Alerte) error {
	_, err := tx.ExecContext(ctx, `UPDATE alertes SET etat = ?, active_le = ?, fin = ?, valeur_debut = ?, valeur = ?,
		valeur_max = ?, resume = ?, description = ? WHERE id = ?`,
		a.Etat, versMs(a.ActiveLe), versMs(a.Fin), a.ValeurDebut, a.Valeur, a.ValeurMax, a.Resume, a.Description, a.ID)
	return err
}

func (m *Moteur) inserer(ctx context.Context, tx *sql.Tx, a *Alerte) (int64, error) {
	etq, err := json.Marshal(a.Etiquettes.Map())
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin,
		valeur_debut, valeur_max, valeur, resume, description) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Regle, string(etq), a.Gravite, a.Etat, versMs(a.Debut), versMs(a.ActiveLe), versMs(a.Fin),
		a.ValeurDebut, a.ValeurMax, a.Valeur, a.Resume, a.Description)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// --- Lecture de l'état ---------------------------------------------------------------

// EnCours renvoie une copie des alertes en cours (actives et en attente),
// triées par gravité puis début.
func (m *Moteur) EnCours() []Alerte {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Alerte
	for _, r := range m.regles {
		for _, a := range r.alertes {
			out = append(out, *a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if gi, gj := rangGravite(out[i].Gravite), rangGravite(out[j].Gravite); gi != gj {
			return gi < gj
		}
		return out[i].Debut.Before(out[j].Debut)
	})
	return out
}

func rangGravite(g string) int {
	switch g {
	case Critique:
		return 0
	case Avertissement:
		return 1
	}
	return 2
}

// Sante : état d'évaluation de chaque règle chargée.
func (m *Moteur) Sante() []SanteRegle {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]SanteRegle, 0, len(m.regles))
	for _, r := range m.regles {
		s := SanteRegle{Nom: r.def.Nom, Groupe: r.def.Groupe, Active: true, Erreur: r.erreur, Derniere: r.derniere,
			Duree: r.duree, Intervalle: r.intervalle, TempsTotal: r.tempsTotal, Resultats: r.resultats, Evaluations: r.nbEvaluation, Erreurs: r.nbErreurs}
		for _, a := range r.alertes {
			if a.Etat == Active {
				s.EnAlerte++
			} else {
				s.EnAttente++
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nom < out[j].Nom })
	return out
}

// DerniereEvaluationOK : dernière fois où toutes les règles dues ont été
// évaluées sans erreur de stockage. Le heartbeat externe s'arrête si elle est
// trop ancienne (le serveur ne peut plus évaluer ses règles).
func (m *Moteur) DerniereEvaluationOK() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.derniereOK
}

// DureeCumulee : temps total passé à évaluer les règles depuis le démarrage
// (métrique interne : sa hausse par minute = coût du moteur).
func (m *Moteur) DureeCumulee() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cumul
}

// exprEvaluee : expression de la règle, sauf pour les machines qui portent un
// modèle qui la remplace (SPEC § 24.2). Une règle de modèle n'est jamais
// remplacée.
//
// Deuxième « unless » (SPEC § 186) : une règle qui regroupe sans garder
// l'étiquette instance (ex. « max by (name) (…) » d'une ancienne règle
// UniFi) donne des séries sans machine, que le premier filtre ne peut pas
// rattacher : elle doublait alors l'alerte du modèle. group(…) n'a aucune
// étiquette, donc « on (instance) » le compare aux seules séries sans
// instance : elles sont retirées dès qu'au moins une machine porte le
// modèle. Les séries qui ont une instance suivent le premier filtre.
func (m *Moteur) exprEvaluee(r *Regle) string {
	if m.opt.Remplacees == nil || !m.opt.Remplacees(r.Nom) || strings.HasPrefix(r.Origine, "modele:") {
		return r.Expr
	}
	serie := `mirador_machine_regle_remplacee{regle="` + r.Nom + `"}`
	return "((" + r.Expr + ") unless on (instance) " + serie + ") unless on (instance) group(" + serie + ")"
}

// aDesActives (sous verrou) : la règle a au moins une alerte active.
func (r *etatRegle) aDesActives() bool {
	for _, a := range r.alertes {
		if a.Etat == Active {
			return true
		}
	}
	return false
}
