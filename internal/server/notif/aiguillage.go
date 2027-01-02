// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/heuresure"
)

// Aiguillage (SPEC.md § 17.6) : reçoit les débuts et fins d'alertes du
// moteur, les range par groupe (alertname + instance par défaut), applique la
// sourdine, attend un peu pour regrouper ce qui arrive ensemble, envoie, puis
// rappelle tant qu'une alerte n'est pas acquittée. Même logique
// qu'Alertmanager (group_wait, group_interval, repeat_interval).

// Envoyeur : envoie un message (canaux et bascule : partie 3 ; mode ombre :
// noté seulement). Doit noter lui-même l'envoi dans l'historique.
type Envoyeur interface {
	Envoyer(ctx context.Context, m *Message, r *Reglages)
}

// Options de l'aiguillage.
type Options struct {
	DB         *sql.DB
	EnCours    func() []alertes.Alerte // alertes en cours du moteur
	Envoyeur   Envoyeur                // canaux (mode actif)
	Journal    *slog.Logger
	Maintenant func() time.Time
	// Logs : recherche des extraits joints aux messages (nil : aucun).
	Logs ChercheurLogs
	// Changement : dernier changement de la machine dans l'heure qui
	// précède le début de l'alerte (SPEC § 47), texte court ; nil : aucun.
	Changement func(ctx context.Context, machine string, avant time.Time) (quand time.Time, texte string, ok bool)
	// Conteneurs : conteneurs vus par les agents, pour réunir les
	// conteneurs en boucle d'une même panne (SPEC § 220) ; nil : une
	// alerte par conteneur.
	Conteneurs ChercheurConteneurs
	// Raison : raison précise d'une alerte, connue ailleurs que dans ses
	// étiquettes (sonde en échec : « délai dépassé », SPEC § 224.9) ; texte
	// court ou vide. nil : aucune.
	Raison func(ctx context.Context, a *alertes.Alerte) string
	// Onduleur : état relu de l'onduleur d'une machine ; avant : moment où
	// il répondait encore (SPEC § 436). nil : la fin de l'alerte suffit.
	Onduleur func(ctx context.Context, machine string, avant time.Time) EtatOnduleur
}

type suivi struct {
	a        alertes.Alerte
	notifiee bool // son début a été envoyé
	resolue  bool
	// instable : nombre de débuts dans l'heure quand l'alerte est devenue
	// instable (SPEC § 224.12), 0 sinon ; annoncee : le message l'a dit.
	instable int
	annoncee bool
	// Onduleur (courant.go) : alerte fermée le « fin », état pas encore
	// relu ou courant pas revenu ; relu : au moins une fois sans retour.
	perdue, relu, absent bool
	fin, reluLe          time.Time
}

type groupe struct {
	cle          string
	note         string // clé sans secret (historique des envois, téléphone) : groupeNote
	cree         time.Time
	dernierEnvoi time.Time
	// alertes : rangées par leurs étiquettes, comparées en entier. Jamais par
	// Etiquettes.Hash() : cette empreinte n'a pas de secret, un agent peut
	// fabriquer une alerte qui a celle d'une autre et prendre sa place. Pareil
	// pour toutes les tables par alerte de ce paquet.
	alertes map[labels.Labels]*suivi
}

// Aiguilleur : état de l'aiguillage.
type Aiguilleur struct {
	opt Options

	mu       sync.Mutex
	groupes  map[string]*groupe
	reglages Reglages
	sourdine *Sourdine
	acquis   map[int64]bool
	// acquisPar : qui a pris en charge (relu en base à chaque rechargement).
	// La copie du moteur n'est lue qu'au démarrage : un rappel après la fin
	// d'une prise en charge disait encore « acquittée par … », sans bouton
	// « Acquitter » (revue du 17/12, SPEC § 232).
	acquisPar map[int64]string
	// aRappeler : alertes dont la prise en charge vient d'expirer (rappel
	// au prochain tour, sans attendre l'intervalle des rappels).
	aRappeler map[int64]bool
	// escaladees : alertes déjà envoyées au canal de secours (une fois).
	escaladees map[int64]bool
	gens       map[string]int64
	chargeLe   time.Time
	enSourd    map[labels.Labels]string // dernière raison de sourdine par alerte (affichage)
	// deplacees : alertes passées dans le groupe de leur site (site
	// injoignable) → clé de ce groupe, pour y ranger aussi leur fin.
	deplacees map[labels.Labels]string
	sitesBas  map[string]SiteInjoignable // sites injoignables au dernier tour
	courants  map[string]*coupureCourant // coupures de courant par site (courant.go)
	prep      *Actives                   // alertes actives rangées pour la sourdine (une fois par tour)
	// Conteneurs en boucle d'une même panne (SPEC § 220) : graphe relu
	// chaque minute, décisions refaites à chaque tour.
	graphe *grapheConteneurs
	reg    *regroupement
	// debuts : heures des débuts de la dernière heure par alerte, pour
	// repérer les alertes instables (instable.go, SPEC § 224.12).
	debuts map[labels.Labels][]time.Time
	// arrivee : une alerte vient d'être reçue, l'heure du prochain tour est
	// à revoir (Boucle).
	arrivee chan struct{}
}

// Nouveau crée l'aiguillage. Les alertes déjà actives (redémarrage) sont
// considérées comme déjà envoyées : pas de doublon, rappels repris.
func Nouveau(ctx context.Context, opt Options) (*Aiguilleur, error) {
	if opt.Journal == nil {
		opt.Journal = slog.New(slog.DiscardHandler)
	}
	if opt.Maintenant == nil {
		opt.Maintenant = heuresure.Maintenant
	}
	g := &Aiguilleur{opt: opt, arrivee: make(chan struct{}, 1), groupes: map[string]*groupe{}, gens: map[string]int64{}, enSourd: map[labels.Labels]string{},
		deplacees: map[labels.Labels]string{}, escaladees: map[int64]bool{}, courants: map[string]*coupureCourant{}}
	if err := g.recharger(ctx, true); err != nil {
		return nil, err
	}
	t := opt.Maintenant()
	var actives []alertes.Alerte
	for _, a := range opt.EnCours() {
		if a.Etat == alertes.Active {
			actives = append(actives, a)
		}
	}
	// Une alerte en sourdine (maintenance, silence, dépendance…) n'a pas
	// été envoyée : elle reste « à annoncer » et partira à la fin de la
	// sourdine (revue du 16/12, SPEC § 230.2 ; avant, le redémarrage la
	// marquait envoyée et elle ne partait jamais).
	prep := g.sourdine.Preparer(actives)
	// Dernier envoi de chaque groupe (historique) : une alerte devenue
	// active juste avant l'arrêt, encore dans l'attente de regroupement, n'a
	// jamais été annoncée ; une alerte finie dont le message attendait
	// l'intervalle du groupe non plus (revue du 17/12, SPEC § 232).
	envois, errEnvois := derniersEnvois(ctx, opt.DB)
	if errEnvois != nil {
		opt.Journal.Warn("historique des envois illisible : alertes en cours supposées annoncées", "erreur", errEnvois)
	}
	// Infos gardées pour le condensé et conteneurs regroupés sous une autre
	// panne : jamais envoyés seuls, ils ne doivent pas passer pour annoncés
	// (rappel et fin partaient alors un par un ; revue du 22/12, SPEC § 285).
	reg := g.graphe.regrouper(opt.EnCours())
	for _, a := range actives {
		gr := g.groupeRepris(a, envois, t)
		envoyee := g.sourdine.RaisonAvec(&a, prep, t) == "" && reg.raison(a.Etiquettes) == "" &&
			(a.Gravite != alertes.Info || !g.reglages.condenseActif())
		if envoyee && envois != nil && t.Sub(a.ActiveLe) < fenetreReprise && envois[gr.note].Before(a.ActiveLe) {
			envoyee = false // pas encore annoncée à l'arrêt : partira
		}
		gr.alertes[a.Etiquettes] = &suivi{a: a, notifiee: envoyee}
		if envoyee {
			gr.dernierEnvoi = t
		}
	}
	if envois != nil {
		g.reprendreFins(ctx, envois, t)
		g.reprendreEscalades(envois)
	}
	return g, nil
}

// groupeRepris (au démarrage) : groupe où l'alerte était suivie avant
// l'arrêt. Les pannes d'un site injoignable sont annoncées ensemble, sous la
// clé du site : cherchées sous la leur, elles semblaient jamais annoncées
// (second « Site injoignable »), et leur retour n'était jamais dit (revue du
// 22/12, SPEC § 285).
func (g *Aiguilleur) groupeRepris(a alertes.Alerte, envois map[string]time.Time, t time.Time) *groupe {
	gr := g.groupeDe(a, t)
	annonce := func(cle string) bool {
		d, ok := envois[cle]
		return ok && !d.Before(a.ActiveLe) && d.After(envois[gr.note])
	}
	panne, cle := g.sourdine.estPanne(&a), ""
	if site := g.sourdine.siteCourant(&a); site != "" && (panne || g.sourdine.estOnduleur(&a)) && annonce(prefixeCourant+site) {
		cle = prefixeCourant + site
	}
	if site := g.sourdine.siteDe(a.Machine()); site != "" && panne && annonce(prefixeSite+site) && envois[prefixeSite+site].After(envois[cle]) {
		cle = prefixeSite + site
	}
	if cle == "" {
		return gr
	}
	gs := g.groupes[cle]
	if gs == nil {
		gs = &groupe{cle: cle, note: cle, cree: debutActif(&a), alertes: map[labels.Labels]*suivi{}}
		g.groupes[cle] = gs
	}
	g.deplacees[a.Etiquettes] = cle
	return gs
}

// reprendreEscalades (au démarrage) : une alerte dont le groupe a eu un
// message après son délai d'escalade a déjà été escaladée. La marque n'est
// qu'en mémoire : chaque redémarrage renvoyait l'escalade (revue du 22/12,
// SPEC § 285).
func (g *Aiguilleur) reprendreEscalades(envois map[string]time.Time) {
	for _, gr := range g.groupes {
		gravite := alertes.Info // la plus grave du groupe, comme decider
		for _, s := range gr.alertes {
			if s.notifiee && !s.resolue && rang(s.a.Gravite) < rang(gravite) {
				gravite = s.a.Gravite
			}
		}
		delai := time.Duration(g.reglages.Routes[gravite].Escalade)
		if delai <= 0 {
			continue
		}
		for _, s := range gr.alertes {
			if s.notifiee && !s.resolue && !s.a.ActiveLe.IsZero() && !envois[gr.note].Before(s.a.ActiveLe.Add(delai)) {
				g.escaladees[s.a.ID] = true
			}
		}
	}
}

// fenetreReprise : au démarrage, seules les alertes de ce dernier moment
// sont regardées dans l'historique des envois. Au-delà, l'historique a pu
// être purgé : l'alerte est supposée annoncée (jamais de doublon).
const fenetreReprise = 30 * time.Minute

// derniersEnvois : heure du dernier envoi (tous canaux, mode ombre
// compris) de chaque groupe. nil, nil sans base (tests).
func derniersEnvois(ctx context.Context, db *sql.DB) (map[string]time.Time, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT groupe, MAX(le) FROM envois GROUP BY groupe`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var groupe string
		var le int64
		if err := rows.Scan(&groupe, &le); err != nil {
			return nil, err
		}
		out[groupe] = time.UnixMilli(le)
	}
	return out, rows.Err()
}

// reprendreFins (au démarrage) : alertes finies depuis peu dont le début a
// été annoncé mais pas la fin (aucun envoi du groupe depuis) : leur fin
// partira au tour suivant, à l'intervalle du groupe.
func (g *Aiguilleur) reprendreFins(ctx context.Context, envois map[string]time.Time, t time.Time) {
	recentes, err := alertes.HistoriquePeriode(ctx, g.opt.DB, t.Add(-fenetreReprise), t, 500)
	if err != nil {
		g.opt.Journal.Warn("fins d'alertes en attente à l'arrêt non relues", "erreur", err)
		return
	}
	for _, a := range recentes {
		if a.Etat != alertes.Resolue || a.Fin.IsZero() || t.Sub(a.Fin) >= fenetreReprise {
			continue
		}
		gr := g.groupeRepris(a, envois, t)
		d := envois[gr.note]
		if d.Before(a.ActiveLe) {
			continue // début jamais annoncé
		}
		if !d.Before(a.Fin) && !(g.sourdine.estOnduleur(&a) && strings.HasPrefix(gr.cle, prefixeCourant) && !g.retourAnnonce(ctx, gr.note, a.Fin)) {
			continue // fin déjà dite
		}
		h := a.Etiquettes
		if _, ok := gr.alertes[h]; ok {
			continue // revenue depuis : suivie comme en cours
		}
		s := &suivi{a: a, notifiee: true, resolue: true}
		if g.sourdine.estOnduleur(&a) { // état de l'onduleur à relire d'abord
			s.resolue = false
			s.finOnduleur(a.Fin)
		}
		gr.alertes[h] = s
		if d.After(gr.dernierEnvoi) {
			gr.dernierEnvoi = d
		}
	}
}

// retourAnnonce : « Courant revenu » envoyé depuis ce moment ? Pendant une
// coupure, un message plus récent que la fin de l'alerte de l'onduleur peut ne
// parler que d'une machine de plus (SPEC § 468). Dans le doute (lecture
// ratée), faux : l'onduleur est relu, au pire le retour est dit deux fois.
func (g *Aiguilleur) retourAnnonce(ctx context.Context, groupe string, depuis time.Time) bool {
	debut := func(l i18n.Langue) string {
		x, _, _ := strings.Cut(i18n.T(l, "Courant revenu : site %s"), "%s")
		return x
	}
	var n int
	err := g.opt.DB.QueryRowContext(ctx, `SELECT count(*) FROM envois WHERE le >= ? AND groupe = ? AND (instr(texte, ?) OR instr(texte, ?))`,
		ms(depuis), groupe, debut(i18n.FR), debut(i18n.EN)).Scan(&n)
	return err == nil && n > 0
}

// Recevoir : appelé par le moteur après chaque évaluation. Les alertes sont
// rangées tout de suite dans leur groupe (l'attente de regroupement part de
// leur arrivée) ; l'envoi se fait au tour suivant. Rapide, ne bloque pas.
func (g *Aiguilleur) Recevoir(evs []alertes.Evenement) {
	defer func() {
		select {
		case g.arrivee <- struct{}{}:
		default: // déjà dit
		}
	}()
	t := g.opt.Maintenant()
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, e := range evs {
		h := e.Alerte.Etiquettes
		gr := g.groupes[g.deplacees[h]] // alerte rangée dans le groupe de son site
		if gr == nil {
			gr = g.groupeDe(e.Alerte, t)
		}
		s := gr.alertes[h]
		if s == nil && e.Type != "debut" {
			// Fin d'une alerte rangée dans un autre groupe (« Grouper par »
			// changé pendant qu'elle était en cours) : sans cela sa fin
			// n'était jamais annoncée et les rappels continuaient
			// (relecture du 21/11).
			for _, x := range g.groupes {
				if y := x.alertes[h]; y != nil {
					s = y
					break
				}
			}
		}
		switch {
		case e.Type == "debut":
			n := g.noterDebut(h, t)
			if s == nil || s.resolue { // nouvelle (ou revenue avant l'envoi de sa fin)
				ns := &suivi{a: e.Alerte, notifiee: s != nil && s.notifiee}
				if s != nil {
					ns.instable, ns.annoncee = s.instable, s.annoncee
				}
				gr.alertes[h], s = ns, ns
			}
			if s.perdue { // de nouveau sur batterie
				s.a, s.perdue, s.relu, s.absent = e.Alerte, false, false, false
			}
			if n >= InstableNombre && s.instable == 0 { // SPEC § 224.12
				s.instable = n
			}
		case s != nil && g.sourdine.estOnduleur(&e.Alerte):
			s.finOnduleur(e.Alerte.Fin)
		case s != nil:
			s.a, s.resolue = e.Alerte, true
		}
	}
}

// rythmeTour : un tour au moins toutes les 5 s.
const rythmeTour = 5 * time.Second

// Boucle : un tour toutes les 5 s jusqu'à l'arrêt, ou plus tôt, à la seconde
// où l'attente d'un message finit (SPEC § 523) : une alerte critique part 10 s
// après son début, au lieu de 10 à 15.
func (g *Aiguilleur) Boucle(ctx context.Context) {
	dernier := time.Now()
	for {
		minuterie := time.NewTimer(min(time.Until(dernier.Add(rythmeTour)), g.avantEnvoi()))
		select {
		case <-ctx.Done():
			minuterie.Stop()
			return
		case <-g.arrivee: // alerte reçue : la prochaine échéance a pu avancer
			minuterie.Stop()
		case <-minuterie.C:
			g.Tour(ctx)
			dernier = time.Now()
		}
	}
}

// avantEnvoi : temps avant la fin de la plus proche attente d'un groupe qui a
// quelque chose à dire. Une attente déjà finie ne compte pas : le message est
// retenu pour une autre raison (sourdine, site…), revue à chaque tour.
func (g *Aiguilleur) avantEnvoi() time.Duration {
	t, plus := g.opt.Maintenant(), rythmeTour
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, gr := range g.groupes {
		if !gr.dernierEnvoi.IsZero() {
			continue // suite d'un message : des minutes, le tour ordinaire suffit
		}
		for _, s := range gr.alertes {
			if s.notifiee || s.resolue {
				continue
			}
			if d := gr.cree.Add(time.Duration(g.reglages.Routes[s.a.Gravite].Attente)).Sub(t); d > 0 {
				plus = min(plus, d)
			}
		}
	}
	return plus
}

// recharger relit réglages, sourdine et acquittements si leur compteur a
// changé (ou chaque minute : groupes des machines, silences qui commencent).
func (g *Aiguilleur) recharger(ctx context.Context, force bool) error {
	t := g.opt.Maintenant()
	change := force || t.Sub(g.chargeLe) >= time.Minute
	gens := map[string]int64{}
	for _, n := range []string{"notif", "sourdine", "acquittements"} {
		v, err := alertes.LireGeneration(ctx, g.opt.DB, n)
		if err != nil {
			return err
		}
		gens[n] = v
		change = change || v != g.gens[n]
	}
	if !change {
		return nil
	}
	r, err := LireReglages(ctx, g.opt.DB)
	if err != nil {
		return err
	}
	s, err := Charger(ctx, g.opt.DB, r.ReglesPanne, t)
	if err != nil {
		return err
	}
	for _, n := range r.Courantes() {
		s.reglesCourant[n] = true
	}
	if ids, err := expirerAcquittements(ctx, g.opt.DB, t); err != nil {
		return err
	} else if len(ids) > 0 {
		g.mu.Lock()
		if g.aRappeler == nil {
			g.aRappeler = map[int64]bool{}
		}
		for _, id := range ids {
			g.aRappeler[id] = true
		}
		g.mu.Unlock()
	}
	ac, acPar, err := acquittees(ctx, g.opt.DB, t)
	if err != nil {
		return err
	}
	graphe := g.chargerGraphe(ctx)
	g.mu.Lock()
	g.reglages, g.sourdine, g.acquis, g.acquisPar, g.gens, g.chargeLe = r, s, ac, acPar, gens, t
	g.graphe = graphe
	g.mu.Unlock()
	return nil
}

// cleGroupe : valeurs des étiquettes de regroupement.
func cleGroupe(a *alertes.Alerte, par []string) string {
	var b strings.Builder
	for i, n := range par {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(n + "=" + a.Etiquettes.Get(n))
	}
	return b.String()
}

// groupeDe (sous verrou) : groupe de l'alerte, créé si besoin.
func (g *Aiguilleur) groupeDe(a alertes.Alerte, t time.Time) *groupe {
	cle := cleGroupe(&a, g.reglages.GrouperPar)
	gr := g.groupes[cle]
	if gr == nil {
		gr = &groupe{cle: cle, note: groupeNote(cle, a.Etiquettes), cree: t, alertes: map[labels.Labels]*suivi{}}
		g.groupes[cle] = gr
	}
	return gr
}

// Tour : traite les événements reçus, décide des envois.
func (g *Aiguilleur) Tour(ctx context.Context) {
	if err := g.recharger(ctx, false); err != nil {
		g.opt.Journal.Error("notifications : relecture des réglages", "erreur", err)
	}
	t := g.opt.Maintenant()
	var actives []alertes.Alerte
	tous := g.opt.EnCours()
	for _, a := range tous {
		if a.Etat == alertes.Active {
			actives = append(actives, a)
		}
	}

	// Conteneurs en boucle d'une même panne (SPEC § 220) : calculé hors
	// verrou (le graphe n'est jamais modifié après sa lecture).
	g.mu.Lock()
	graphe := g.graphe
	g.mu.Unlock()
	reg := graphe.regrouper(tous)
	g.relireOnduleurs(ctx, t)

	g.mu.Lock()
	// Les alertes actives rafraîchissent leur copie (valeur, résumé, numéro).
	parEtiquettes := make(map[labels.Labels]alertes.Alerte, len(actives))
	for _, a := range actives {
		parEtiquettes[a.Etiquettes] = a
	}
	// Site injoignable (site.go) : les pannes de ses machines passent dans
	// un seul groupe, donc un seul message.
	g.sitesBas = g.sourdine.sitesInjoignables(actives)
	g.prep = g.sourdine.Preparer(actives) // une fois par tour (SPEC § 141)
	g.reg = reg
	g.suivreCourant(t) // avant les sites : la cause est connue
	g.regrouperSites(g.sitesBas)
	g.purgerDebuts(t)
	enSourd := map[labels.Labels]string{}
	var messages []*Message
	cles := make([]string, 0, len(g.groupes))
	for c := range g.groupes {
		cles = append(cles, c)
	}
	sort.Strings(cles)
	for _, c := range cles {
		gr := g.groupes[c]
		if m := g.decider(gr, t, actives, parEtiquettes, enSourd); m != nil {
			messages = append(messages, m)
		}
		if len(gr.alertes) == 0 {
			delete(g.groupes, c)
		}
	}
	g.enSourd = enSourd
	r := g.reglages
	g.mu.Unlock()

	if m, err := g.condense(ctx, &r, t); err != nil { // SPEC § 224.13
		g.opt.Journal.Error("notifications : condensé des infos", "erreur", err)
	} else if m != nil {
		if r.Mode == Ombre {
			noterOmbre(ctx, g.opt.DB, m, &r, g.opt.Journal)
		} else {
			g.opt.Envoyeur.Envoyer(ctx, m, &r)
		}
	}

	for _, m := range messages {
		g.ajouterExtraits(ctx, m, &r, t)
		g.ajouterLignesCause(ctx, m, &r, t)
		g.ajouterChangements(ctx, m, i18n.Lire(r.Langue))
		g.ajouterRaisons(ctx, m)
		g.ajouterRecurrences(ctx, m, t)
		if r.Mode == Ombre {
			noterOmbre(ctx, g.opt.DB, m, &r, g.opt.Journal)
			continue
		}
		g.opt.Envoyeur.Envoyer(ctx, m, &r)
	}
}

// decider (sous verrou) : message à envoyer pour un groupe, ou nil.
func (g *Aiguilleur) decider(gr *groupe, t time.Time, actives []alertes.Alerte, parEtiquettes map[labels.Labels]alertes.Alerte,
	enSourd map[labels.Labels]string) *Message {
	var nouvelles, toujours, resolues []alertes.Alerte
	gravite := alertes.Info
	for h, s := range gr.alertes {
		if a, ok := parEtiquettes[h]; ok && !s.resolue {
			s.a = a
			s.a.AcquitteePar = g.acquisPar[a.ID] // état en base, pas la copie du moteur
		}
		if s.resolue {
			if s.instable > 0 && s.notifiee && !g.enCalme(h, t) {
				continue // instable : sa fin attend le calme (SPEC § 224.12)
			}
			if s.notifiee {
				resolues = append(resolues, s.a)
			} else {
				delete(gr.alertes, h) // jamais annoncée : sa fin ne l'est pas non plus
				delete(g.deplacees, h)
				g.oublier(s.a.ID)
			}
			continue
		}
		raison := g.sourdine.RaisonAvec(&s.a, g.prep, t)
		if raison == "" && !s.notifiee && s.a.Gravite == alertes.Info && g.reglages.condenseActif() {
			raison = RaisonCondense // SPEC § 224.13 : partira dans le condensé du jour
		}
		if raison == "" {
			raison = g.reg.raison(h) // conteneur impacté par une autre panne (SPEC § 220)
		}
		if raison != "" {
			enSourd[h] = raison
			continue
		}
		if g.reg.enAttente(h) && t.Sub(debutActif(&s.a)) < RetenueRacine {
			continue // la cause est en panne, son alerte va partir : on attend un peu
		}
		if g.retenue(gr, s, t) {
			continue // tout le site va peut-être tomber : on attend un peu
		}
		if rang(s.a.Gravite) < rang(gravite) {
			gravite = s.a.Gravite
		}
		if s.notifiee {
			toujours = append(toujours, s.a)
		} else {
			nouvelles = append(nouvelles, s.a)
		}
	}
	if len(resolues) > 0 && len(nouvelles) == 0 && len(toujours) == 0 {
		gravite = resolues[0].Gravite
	}
	route := g.reglages.Routes[gravite]
	m := &Message{Le: t, Groupe: gr.cle, GroupeNote: gr.note, Gravite: gravite, Son: route.Son, Site: groupeSite(gr.cle), Courant: g.courantDe(gr)}
	if m.Site != "" && retourEnCours(resolues, append(nouvelles, toujours...), t) {
		return nil // des machines du site reviennent : on attend les autres
	}
	switch {
	case len(nouvelles)+len(resolues) > 0:
		attendre := gr.cree.Add(time.Duration(route.Attente))
		if !gr.dernierEnvoi.IsZero() {
			attendre = gr.dernierEnvoi.Add(g.attenteSuite(m.Courant, nouvelles, resolues, time.Duration(route.Intervalle)))
		}
		if t.Before(attendre) {
			return nil
		}
		m.Type = TypeAlerte
		if len(nouvelles) == 0 {
			m.Type = TypeResolution
			m.Son = false
		}
		trier(nouvelles)
		trier(toujours)
		trier(resolues)
		m.Actives, m.Nouvelles, m.Resolues = append(nouvelles, toujours...), len(nouvelles), resolues
		for _, a := range toujours { // ce message les rappelle déjà
			delete(g.aRappeler, a.ID)
		}
	case len(toujours) > 0 && g.aEscalader(toujours, route, t):
		// Escalade : pas prises en charge à temps → aussi au canal de secours.
		for _, a := range toujours {
			if !g.acquis[a.ID] && !g.escaladees[a.ID] && !a.ActiveLe.IsZero() && !t.Before(a.ActiveLe.Add(time.Duration(route.Escalade))) {
				m.Actives = append(m.Actives, a)
				g.escaladees[a.ID] = true
			}
		}
		trier(m.Actives)
		m.Type, m.Son, m.Escalade = TypeRappel, route.Son, true
	case len(toujours) > 0 && (g.rappelForce(toujours) || route.Rappel > 0 && !t.Before(gr.dernierEnvoi.Add(time.Duration(route.Rappel)))):
		for _, a := range toujours {
			if !g.acquis[a.ID] {
				m.Actives = append(m.Actives, a)
			}
			delete(g.aRappeler, a.ID)
		}
		gr.dernierEnvoi = t // même si tout est acquitté : prochain rappel dans un intervalle
		if len(m.Actives) == 0 {
			return nil
		}
		trier(m.Actives)
		m.Type, m.Son = TypeRappel, false
	default:
		return nil
	}
	gr.dernierEnvoi = t
	for h, s := range gr.alertes { // instables : le dire une fois (SPEC § 224.12)
		if s.instable > 0 && (!s.annoncee || s.resolue) && dansMessage(m, h) {
			if m.Instables == nil {
				m.Instables = map[string]int{}
			}
			m.Instables[cleAlerte(h)] = s.instable
			s.annoncee = true
		}
	}
	envoyees := make(map[labels.Labels]bool, len(m.Actives))
	for i := range m.Actives {
		envoyees[m.Actives[i].Etiquettes] = true
	}
	// Fins annoncées par ce message. Une alerte instable finie dont la fin
	// attend le calme n'y est pas : elle reste suivie, sinon sa fin ne
	// partait jamais si une autre alerte du groupe partait avant (revue du
	// 17/12, SPEC § 232).
	finies := make(map[labels.Labels]bool, len(m.Resolues))
	for i := range m.Resolues {
		finies[m.Resolues[i].Etiquettes] = true
	}
	for h, s := range gr.alertes {
		if s.resolue && finies[h] {
			delete(gr.alertes, h)
			delete(g.deplacees, h)
			g.oublier(s.a.ID)
		} else if envoyees[h] {
			// Seules les alertes du message sont « annoncées » : une alerte
			// retenue (cause en panne, site qui tombe) ou en sourdine
			// partira plus tard (revue du 16/12, SPEC § 230).
			s.notifiee = true
		}
	}
	m.Dependantes = g.dependantes(m.Actives, actives)
	for _, a := range m.Actives { // cause racine de conteneurs en boucle (SPEC § 220)
		if rr := g.reg.causeDe(a.Etiquettes); rr != nil {
			if m.Causes == nil {
				m.Causes = map[string]Cause{}
			}
			m.Causes[cleAlerte(a.Etiquettes)] = rr.cause(i18n.Lire(g.reglages.Langue))
		}
	}
	g.reglages.sansSonLaNuit(m, t) // heures calmes (revue du 29/11)
	return m
}

// dependantes : nombre d'alertes tues parce qu'une machine du message est en
// panne (le message le dit : « + N alertes d'équipements dépendants »).
func (g *Aiguilleur) dependantes(dans, actives []alertes.Alerte) int {
	if g.sourdine == nil {
		return 0
	}
	pannes := map[string]bool{}
	for _, a := range dans {
		if g.sourdine.reglesPanne[a.Regle] {
			pannes[a.Machine()] = true
		}
	}
	if len(pannes) == 0 {
		return 0
	}
	n := 0
	for i := range actives {
		if p := g.sourdine.parentEnPanne(&actives[i], g.prep); p != "" && pannes[p] {
			n++
		}
	}
	return n
}

func rang(g string) int {
	switch g {
	case alertes.Critique:
		return 0
	case alertes.Avertissement:
		return 1
	}
	return 2
}

func trier(as []alertes.Alerte) {
	sort.Slice(as, func(i, j int) bool {
		if as[i].Debut.Equal(as[j].Debut) {
			return labels.Compare(as[i].Etiquettes, as[j].Etiquettes) < 0
		}
		return as[i].Debut.Before(as[j].Debut)
	})
}

// oublier : alerte terminée et retirée de son groupe ; ses marques
// d'escalade et de rappel ne servent plus (relecture du 21/11 : elles
// restaient pour toujours).
func (g *Aiguilleur) oublier(id int64) {
	delete(g.escaladees, id)
	delete(g.aRappeler, id)
}

// RaisonSourdine : pourquoi une alerte est en sourdine (dernier tour), "" sinon.
func (g *Aiguilleur) RaisonSourdine(a *alertes.Alerte) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.enSourd[a.Etiquettes]
}

// Mode en cours (ombre ou actif).
func (g *Aiguilleur) Mode() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reglages.Mode
}

// --- Historique des envois -------------------------------------------------------------

// Envoi : une ligne de l'historique.
type Envoi struct {
	Le                                   time.Time
	Canal, Groupe, Gravite, Type, Statut string
	Nb                                   int
	Duree                                time.Duration
	Secours                              bool
	Erreur, Texte                        string
}

// TailleMaxHistorique : texte gardé par envoi.
const TailleMaxHistorique = 4096

// NoterEnvoi ajoute une ligne à l'historique des envois.
func NoterEnvoi(ctx context.Context, db *sql.DB, e Envoi) error {
	if len(e.Texte) > TailleMaxHistorique {
		e.Texte = couper(e.Texte, TailleMaxHistorique)
	}
	if len(e.Erreur) > 512 {
		e.Erreur = e.Erreur[:512]
	}
	secours := 0
	if e.Secours {
		secours = 1
	}
	_, err := db.ExecContext(ctx, `INSERT INTO envois(le, canal, groupe, gravite, type, nb, statut, duree_ms, secours, erreur, texte)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ms(e.Le), e.Canal, e.Groupe, e.Gravite, e.Type, e.Nb, e.Statut,
		e.Duree.Milliseconds(), secours, e.Erreur, e.Texte)
	return err
}

// ListerEnvois : derniers envois, plus récents d'abord.
func ListerEnvois(ctx context.Context, db *sql.DB, limite int) ([]Envoi, error) {
	rows, err := db.QueryContext(ctx, `SELECT le, canal, groupe, gravite, type, nb, statut, duree_ms, secours, erreur, texte
		FROM envois ORDER BY id DESC LIMIT ?`, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Envoi
	for rows.Next() {
		var e Envoi
		var le, d, sec int64
		if err := rows.Scan(&le, &e.Canal, &e.Groupe, &e.Gravite, &e.Type, &e.Nb, &e.Statut, &d, &sec, &e.Erreur, &e.Texte); err != nil {
			return nil, err
		}
		e.Le, e.Duree, e.Secours = depuisMs(le), time.Duration(d)*time.Millisecond, sec == 1
		out = append(out, e)
	}
	return out, rows.Err()
}

// PurgerEnvois efface l'historique des envois avant la date donnée.
func PurgerEnvois(ctx context.Context, db *sql.DB, avant time.Time) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM envois WHERE le < ?`, ms(avant))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// noterOmbre : mode ombre, le message est seulement noté (statut « ombre »).
func noterOmbre(ctx context.Context, db *sql.DB, m *Message, r *Reglages, journal *slog.Logger) {
	loc, _ := time.LoadLocation(r.Fuseau)
	txt := Texte(m, r.mise(loc, r.Canaux.Principal))
	if err := NoterEnvoi(ctx, db, Envoi{Le: m.Le, Canal: "ombre", Groupe: m.groupeMontre(), Gravite: m.Gravite, Type: m.Type,
		Nb: m.Nb(), Statut: Ombre, Texte: txt}); err != nil {
		journal.Error("historique des envois", "erreur", err)
	}
}

// rappelForce (sous verrou) : une alerte du groupe vient de sortir de sa
// prise en charge (durée passée) : rappel tout de suite.
func (g *Aiguilleur) rappelForce(toujours []alertes.Alerte) bool {
	for _, a := range toujours {
		if g.aRappeler[a.ID] {
			return true
		}
	}
	return false
}

// aEscalader (sous verrou) : une alerte du groupe n'est toujours pas prise
// en charge après le délai d'escalade de sa gravité (et pas encore escaladée).
func (g *Aiguilleur) aEscalader(toujours []alertes.Alerte, route Route, t time.Time) bool {
	if route.Escalade <= 0 {
		return false
	}
	for _, a := range toujours {
		if !g.acquis[a.ID] && !g.escaladees[a.ID] && !a.ActiveLe.IsZero() && !t.Before(a.ActiveLe.Add(time.Duration(route.Escalade))) {
			return true
		}
	}
	return false
}
