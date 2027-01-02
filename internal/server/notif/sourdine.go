// SPDX-License-Identifier: GPL-3.0-or-later

// Package notif : ce qui se passe entre une alerte et un message (SPEC.md
// § 17.6 et suivants) : mise en sourdine (silences, maintenances,
// inhibitions, dépendances), regroupement, rappels, mode « ombre », puis
// envoi par les canaux (partie 3).
package notif

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // fuseaux horaires embarqués : l'image Docker n'en a pas

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"

	"mirador-stack/internal/heure"
	"mirador-stack/internal/server/alertes"
)

// --- Cibles et sélecteurs ----------------------------------------------------------

// Une cible désigne des alertes :
//   - machine:NOM  → étiquette instance (ou host, ou src_ip) = NOM ;
//   - groupe:NOM   → machines du groupe NOM (réglé sur chaque machine) ;
//   - {…}          → sélecteur d'étiquettes PromQL, ex. {via="collecteur"}.

var analyseSelecteur = parser.NewParser(parser.Options{})

// TailleMaxSelecteur : longueur maximale d'un sélecteur. 16 Kio (SPEC § 216) :
// une liste de quelques centaines de machines choisies dans le sélecteur
// (instance=~"a|b|…") ; avant 1 024 octets.
const TailleMaxSelecteur = 16384

// LireSelecteur vérifie et lit un sélecteur d'étiquettes ({nom="valeur",…}).
func LireSelecteur(s string) ([]*labels.Matcher, error) {
	if len(s) > TailleMaxSelecteur {
		return nil, errors.New("sélecteur trop long (16 Ko au plus) : choisir un site ou un groupe plutôt que des centaines de machines")
	}
	if !strings.HasPrefix(strings.TrimSpace(s), "{") {
		return nil, fmt.Errorf("sélecteur %q : attendu {nom=\"valeur\", …}", s)
	}
	ms, err := analyseSelecteur.ParseMetricSelector(s)
	if err != nil {
		return nil, fmt.Errorf("sélecteur %q : %w", s, err)
	}
	// Au moins un filtre qui ne correspond pas à une valeur vide : sinon le
	// sélecteur viserait toutes les alertes (silence sur tout par erreur).
	for _, m := range ms {
		if !m.Matches("") {
			return ms, nil
		}
	}
	return nil, fmt.Errorf("sélecteur %q : il viserait toutes les alertes (au moins un filtre précis, ex. instance=\"pc1\")", s)
}

func correspond(ms []*labels.Matcher, etq labels.Labels) bool {
	for _, m := range ms {
		if !m.Matches(etq.Get(m.Name)) {
			return false
		}
	}
	return true
}

type cible struct {
	machine, groupe, site string
	filtres               []*labels.Matcher
}

// LireCible vérifie une cible (machine:NOM, groupe:NOM, site:NOM ou
// sélecteur).
func LireCible(s string) (cible, error) {
	if n, ok := strings.CutPrefix(s, "machine:"); ok && n != "" {
		return cible{machine: n}, nil
	}
	if n, ok := strings.CutPrefix(s, "groupe:"); ok && n != "" {
		return cible{groupe: n}, nil
	}
	if n, ok := strings.CutPrefix(s, "site:"); ok && n != "" {
		return cible{site: n}, nil
	}
	ms, err := LireSelecteur(s)
	if err != nil {
		return cible{}, fmt.Errorf("cible : machine:NOM, groupe:NOM, site:NOM ou {sélecteur} (%w)", err)
	}
	return cible{filtres: ms}, nil
}

// touche : l'alerte est-elle visée ? groupes : machine → groupe ; sites :
// machine → site (équipements : site de leur collecteur, SPEC § 81).
func (c cible) touche(a *alertes.Alerte, groupes, sites map[string]string) bool {
	switch {
	case c.machine != "":
		return a.Machine() == c.machine
	case c.groupe != "":
		return groupes[a.Machine()] == c.groupe
	case c.site != "":
		return siteAlerte(a, sites) == c.site
	}
	return correspond(c.filtres, a.Etiquettes)
}

// --- Éléments de sourdine ------------------------------------------------------------

// Silence : alertes tues pendant une période.
type Silence struct {
	ID                  int64
	Selecteur           string
	Debut, Fin          time.Time
	Auteur, Commentaire string
	filtres             []*labels.Matcher
}

// Recurrence : maintenance qui revient (ex. chaque dimanche à 03:00 pendant
// 2 h). Rythme (SPEC § 81) : "" ou "semaine" = les Jours cochés ; "jour" =
// tous les jours ; "mois" = le JourMois de chaque mois (31 = dernier jour
// des mois plus courts).
type Recurrence struct {
	Rythme   string        `json:"rythme,omitempty"`
	Jours    []string      `json:"jours,omitempty"` // lun, mar, mer, jeu, ven, sam, dim
	JourMois int           `json:"jour_mois,omitempty"`
	Heure    string        `json:"heure"` // HH:MM, heure locale du fuseau
	Duree    alertes.Duree `json:"duree"`
	Fuseau   string        `json:"fuseau"` // défaut : fuseau du serveur (SPEC § 167)
}

var joursSemaine = []string{"dim", "lun", "mar", "mer", "jeu", "ven", "sam"} // ordre de time.Weekday

// Valider vérifie une récurrence.
func (r *Recurrence) Valider() error {
	switch r.Rythme {
	case "", "semaine":
		r.Rythme = ""
		if len(r.Jours) == 0 {
			return errors.New("récurrence : au moins un jour (lun…dim)")
		}
		for _, j := range r.Jours {
			if !slices.Contains(joursSemaine, j) {
				return fmt.Errorf("jour %q inconnu (lun, mar, mer, jeu, ven, sam, dim)", j)
			}
		}
	case "jour":
		r.Jours = nil
	case "mois":
		r.Jours = nil
		if r.JourMois < 1 || r.JourMois > 31 {
			return errors.New("récurrence : jour du mois entre 1 et 31")
		}
	default:
		return fmt.Errorf("rythme %q inconnu (jour, semaine, mois)", r.Rythme)
	}
	if r.Rythme != "mois" {
		r.JourMois = 0
	}
	if _, err := time.Parse("15:04", r.Heure); err != nil {
		return fmt.Errorf("heure %q invalide (HH:MM)", r.Heure)
	}
	if d := time.Duration(r.Duree); d < time.Minute || d > 7*24*time.Hour {
		return errors.New("durée de maintenance entre 1 min et 7 j")
	}
	if r.Fuseau == "" {
		r.Fuseau = heure.FuseauDefaut()
	}
	if _, err := time.LoadLocation(r.Fuseau); err != nil {
		return fmt.Errorf("fuseau %q inconnu", r.Fuseau)
	}
	return nil
}

// commence : une fenêtre commence-t-elle le jour j ?
func (r *Recurrence) commence(j time.Time) bool {
	switch r.Rythme {
	case "jour":
		return true
	case "mois":
		dernier := time.Date(j.Year(), j.Month()+1, 0, 0, 0, 0, 0, j.Location()).Day()
		return j.Day() == min(r.JourMois, dernier)
	}
	return slices.Contains(r.Jours, joursSemaine[j.Weekday()])
}

// fenetre : début de la fenêtre du jour j (heure locale du fuseau).
func (r *Recurrence) fenetre(j time.Time, loc *time.Location) time.Time {
	h, _ := time.Parse("15:04", r.Heure)
	return time.Date(j.Year(), j.Month(), j.Day(), h.Hour(), h.Minute(), 0, 0, loc)
}

// enCours : la récurrence couvre-t-elle l'instant t ?
func (r *Recurrence) enCours(t time.Time) bool {
	loc, err := time.LoadLocation(r.Fuseau)
	if err != nil {
		return false
	}
	tl := t.In(loc)
	// Une fenêtre peut avoir commencé les jours précédents (durée ≤ 7 j).
	for k := 0; k <= 7; k++ {
		debut := r.fenetre(tl.AddDate(0, 0, -k), loc)
		if !r.commence(debut) {
			continue
		}
		if !t.Before(debut) && t.Before(debut.Add(time.Duration(r.Duree))) {
			return true
		}
	}
	return false
}

// Prochaine : fenêtre en cours ou prochaine (zéro si aucune dans les
// 62 jours, ce qui n'arrive pas pour une récurrence valide).
func (r *Recurrence) Prochaine(t time.Time) (debut, fin time.Time) {
	loc, err := time.LoadLocation(r.Fuseau)
	if err != nil {
		return
	}
	tl := t.In(loc)
	for k := -7; k <= 62; k++ {
		d := r.fenetre(tl.AddDate(0, 0, k), loc)
		if r.commence(d) && d.Add(time.Duration(r.Duree)).After(t) {
			return d, d.Add(time.Duration(r.Duree))
		}
	}
	return
}

// Fenetres : fenêtres (début, fin) qui touchent [debut, fin), dans l'ordre,
// max au plus (calendrier de la page Silences, SPEC § 248.5).
func (r *Recurrence) Fenetres(debut, fin time.Time, max int) [][2]time.Time {
	loc, err := time.LoadLocation(r.Fuseau)
	if err != nil || !fin.After(debut) {
		return nil
	}
	var out [][2]time.Time
	dl := debut.In(loc)
	jours := int(fin.Sub(debut)/(24*time.Hour)) + 1
	for k := -7; k <= jours && len(out) < max; k++ {
		d := r.fenetre(dl.AddDate(0, 0, k), loc)
		if !r.commence(d) {
			continue
		}
		f := d.Add(time.Duration(r.Duree))
		if f.After(debut) && d.Before(fin) {
			out = append(out, [2]time.Time{d, f})
		}
	}
	return out
}

// Texte : « chaque dim à 03:00 pendant 2h », « chaque jour à … »,
// « le 1 de chaque mois à … ».
func (r *Recurrence) Texte() string {
	switch r.Rythme {
	case "jour":
		return fmt.Sprintf("chaque jour à %s pendant %s", r.Heure, r.Duree)
	case "mois":
		jour := strconv.Itoa(r.JourMois)
		if r.JourMois == 1 {
			jour = "1er"
		}
		if r.JourMois == 31 {
			jour = "dernier jour"
		}
		return fmt.Sprintf("le %s de chaque mois à %s pendant %s", jour, r.Heure, r.Duree)
	}
	return fmt.Sprintf("chaque %s à %s pendant %s", strings.Join(r.Jours, ","), r.Heure, r.Duree)
}

// Maintenance : fenêtre ponctuelle (Debut, Fin) ou récurrente.
type Maintenance struct {
	ID                  int64
	Cible               string
	Debut, Fin          time.Time
	Recurrence          *Recurrence
	Auteur, Commentaire string
	cible               cible
}

func (m *Maintenance) enCours(t time.Time) bool {
	if m.Recurrence != nil {
		return m.Recurrence.enCours(t)
	}
	return !t.Before(m.Debut) && t.Before(m.Fin)
}

// Inhibition : une alerte active « source » tue les alertes « cible » qui
// ont les mêmes valeurs pour les étiquettes Egales.
type Inhibition struct {
	ID              int64
	Source, Cible   string
	Egales          []string
	Commentaire     string
	fsource, fcible []*labels.Matcher
}

// Dependance : les alertes de l'enfant sont tues quand le parent est en panne.
type Dependance struct {
	ID             int64
	Enfant, Parent string
	Commentaire    string
	enfant         cible
}

// Vise : la dépendance vaut-elle pour cette machine entière ? Un sélecteur qui
// regarde autre chose que la machine ne vise que certaines alertes : non.
func (d Dependance) Vise(machine, groupe, site string) bool {
	switch c := d.enfant; {
	case c.machine != "":
		return c.machine == machine
	case c.groupe != "":
		return c.groupe == groupe
	case c.site != "":
		return c.site == site
	default:
		return len(c.filtres) > 0 && !slices.ContainsFunc(c.filtres, func(m *labels.Matcher) bool { return m.Name != "instance" || !m.Matches(machine) })
	}
}

// --- Sourdine : tout ce qui est chargé ---------------------------------------------

// Sourdine : éléments en vigueur, relus en base quand ils changent.
type Sourdine struct {
	silences     []Silence
	maintenances []Maintenance
	inhibitions  []Inhibition
	dependances  []Dependance
	groupes      map[string]string // machine → groupe
	siteMachine  map[string]string // machine → site (maintenances par site)
	reglesPanne  map[string]bool   // règles qui signifient « machine en panne »
	// reglesCourant : règles qui signifient « onduleur sur batterie » (courant.go).
	reglesCourant map[string]bool
	// Sites d'au moins 2 machines (site injoignable, site.go).
	sites   map[string]string   // machine → site
	parSite map[string][]string // site → machines
}

// Raison renvoie pourquoi une alerte est en sourdine à l'instant t ("" si elle
// ne l'est pas). actives : alertes actives (sources d'inhibition, pannes des
// parents). Ordre : maintenance, silence, dépendance, inhibition. Pour
// plusieurs alertes de suite, Preparer puis RaisonAvec (grand parc).
func (s *Sourdine) Raison(a *alertes.Alerte, actives []alertes.Alerte, t time.Time) string {
	return s.RaisonAvec(a, s.Preparer(actives), t)
}

// Actives : alertes actives rangées une fois pour toutes les alertes d'un
// tour (SPEC § 141 : avant, chaque alerte parcourait toutes les actives et
// recalculait leurs empreintes ; 1 000 alertes = 2 millions d'empreintes
// toutes les 5 s, sous verrou, pendant une tempête).
type Actives struct {
	panne  map[string]*tueuses     // par machine en panne : ses alertes de panne
	source []map[string]*tueuses   // par inhibition : valeurs « égales » → sources
	cercle map[labels.Labels]int32 // alertes qui en font taire d'autres (cercles.go)
}

// Preparer range les alertes actives (une fois par tour).
func (s *Sourdine) Preparer(actives []alertes.Alerte) *Actives {
	x := &Actives{panne: map[string]*tueuses{}}
	if s == nil {
		return x
	}
	for j := range actives {
		if p := &actives[j]; s.reglesPanne[p.Regle] {
			ajouterTueuse(x.panne, p.Machine(), p)
		}
	}
	x.source = make([]map[string]*tueuses, len(s.inhibitions))
	for i := range s.inhibitions {
		in := &s.inhibitions[i]
		m := map[string]*tueuses{}
		for j := range actives {
			src := &actives[j]
			if correspond(in.fsource, src.Etiquettes) {
				ajouterTueuse(m, cleEgales(in.Egales, src, s.siteMachine), src)
			}
		}
		x.source[i] = m
	}
	s.chercherCercles(x)
	return x
}

// siteAlerte : site de la machine d'après sa fiche. L'étiquette « site » de
// l'alerte ne compte que sans fiche (règle « by (site) », sonde du serveur) :
// une machine sans site dans sa fiche ne choisit pas le sien (SPEC § 319).
func siteAlerte(a *alertes.Alerte, sites map[string]string) string {
	if s, ok := sites[a.Machine()]; ok {
		return s
	}
	return a.Etiquettes.Get("site")
}

// cleEgales : valeurs des étiquettes qui doivent être égales (inhibition).
func cleEgales(egales []string, a *alertes.Alerte, sites map[string]string) string {
	var b strings.Builder
	for _, e := range egales {
		if e == "site" {
			b.WriteString(siteAlerte(a, sites))
		} else {
			b.WriteString(a.Etiquettes.Get(e))
		}
		b.WriteByte(0)
	}
	return b.String()
}

// RaisonAvec : comme Raison, avec les alertes actives déjà rangées.
func (s *Sourdine) RaisonAvec(a *alertes.Alerte, actives *Actives, t time.Time) string {
	if s == nil {
		return ""
	}
	if actives == nil {
		actives = &Actives{source: make([]map[string]*tueuses, len(s.inhibitions))}
	}
	for i := range s.maintenances {
		m := &s.maintenances[i]
		if m.enCours(t) && m.cible.touche(a, s.groupes, s.siteMachine) {
			return fmt.Sprintf("maintenance %d (%s)", m.ID, m.Cible)
		}
	}
	for i := range s.silences {
		x := &s.silences[i]
		if !t.Before(x.Debut) && t.Before(x.Fin) && correspond(x.filtres, a.Etiquettes) {
			return fmt.Sprintf("silence %d", x.ID)
		}
	}
	if p := s.parentEnPanne(a, actives); p != "" {
		return "dépendance : " + p + " en panne"
	}
	for i := range s.inhibitions {
		in := &s.inhibitions[i]
		if !correspond(in.fcible, a.Etiquettes) {
			continue
		}
		if src := actives.source[i][cleEgales(in.Egales, a, s.siteMachine)].pour(a, actives.cercle); src != nil {
			return fmt.Sprintf("inhibée par %s (%s)", src.Regle, src.Machine())
		}
	}
	return ""
}

// parentEnPanne : nom du parent en panne dont dépend l'alerte ("" sinon).
// Les alertes du parent lui-même ne sont jamais tues par sa propre panne.
func (s *Sourdine) parentEnPanne(a *alertes.Alerte, actives *Actives) string {
	if actives == nil {
		return ""
	}
	for i := range s.dependances {
		d := &s.dependances[i]
		if a.Machine() == d.Parent || !d.enfant.touche(a, s.groupes, s.siteMachine) {
			continue
		}
		if actives.panne[d.Parent].pour(a, actives.cercle) != nil {
			return d.Parent
		}
	}
	return ""
}

// Charger lit les éléments en vigueur (les silences finis ou annulés sont
// laissés en base pour l'historique, mais pas chargés).
func Charger(ctx context.Context, db *sql.DB, reglesPanne []string, t time.Time) (*Sourdine, error) {
	s := &Sourdine{groupes: map[string]string{}, siteMachine: map[string]string{}, reglesPanne: map[string]bool{}, reglesCourant: map[string]bool{}}
	for _, r := range reglesPanne {
		s.reglesPanne[r] = true
	}
	var err error
	if s.silences, err = ListerSilences(ctx, db, false, t); err != nil {
		return nil, err
	}
	if s.maintenances, err = ListerMaintenances(ctx, db); err != nil {
		return nil, err
	}
	if s.inhibitions, err = ListerInhibitions(ctx, db); err != nil {
		return nil, err
	}
	if s.dependances, err = ListerDependances(ctx, db); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT nom, groupe FROM machines WHERE groupe != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n, g string
		if err := rows.Scan(&n, &g); err != nil {
			return nil, err
		}
		s.groupes[n] = g
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.chargerSites(ctx, db, t); err != nil {
		return nil, err
	}
	// Site de chaque machine ; un équipement sans site prend celui de son
	// collecteur (maintenance « site:bureau » : tout le site d'un coup).
	rs, err := db.QueryContext(ctx, `SELECT m.nom, CASE WHEN m.site != '' THEN m.site ELSE COALESCE(c.site, '') END
		FROM machines m LEFT JOIN equipements_collecteur e ON e.machine_id = m.id LEFT JOIN machines c ON c.id = e.collecteur_id`)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var n, site string
		if err := rs.Scan(&n, &site); err != nil {
			return nil, err
		}
		s.siteMachine[n] = site // vide : machine connue, sans site
	}
	if err := rs.Err(); err != nil {
		return nil, err
	}
	return s, nil
}

// --- Base : lecture -------------------------------------------------------------------

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func depuisMs(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v)
}

// ListerSilences : silences en vigueur ou à venir (tous = avec les finis et
// annulés, pour l'historique), plus récents d'abord.
func ListerSilences(ctx context.Context, db *sql.DB, tous bool, t time.Time) ([]Silence, error) {
	q := `SELECT id, selecteur, debut, fin, auteur, commentaire FROM silences`
	var args []any
	if !tous {
		q += ` WHERE annule_le = 0 AND fin > ?`
		args = append(args, ms(t))
	}
	rows, err := db.QueryContext(ctx, q+` ORDER BY id DESC LIMIT 1000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Silence
	for rows.Next() {
		var x Silence
		var d, f int64
		if err := rows.Scan(&x.ID, &x.Selecteur, &d, &f, &x.Auteur, &x.Commentaire); err != nil {
			return nil, err
		}
		x.Debut, x.Fin = depuisMs(d), depuisMs(f)
		if x.filtres, err = LireSelecteur(x.Selecteur); err != nil {
			return nil, fmt.Errorf("silence %d abîmé en base : %w", x.ID, err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ListerMaintenances : toutes les fenêtres.
func ListerMaintenances(ctx context.Context, db *sql.DB) ([]Maintenance, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, cible, debut, fin, recurrence, auteur, commentaire FROM maintenances ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Maintenance
	for rows.Next() {
		var m Maintenance
		var d, f int64
		var rec string
		if err := rows.Scan(&m.ID, &m.Cible, &d, &f, &rec, &m.Auteur, &m.Commentaire); err != nil {
			return nil, err
		}
		m.Debut, m.Fin = depuisMs(d), depuisMs(f)
		if rec != "" {
			m.Recurrence = &Recurrence{}
			if err := json.Unmarshal([]byte(rec), m.Recurrence); err != nil {
				return nil, fmt.Errorf("maintenance %d abîmée en base : %w", m.ID, err)
			}
		}
		if m.cible, err = LireCible(m.Cible); err != nil {
			return nil, fmt.Errorf("maintenance %d abîmée en base : %w", m.ID, err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListerInhibitions : toutes les inhibitions.
func ListerInhibitions(ctx context.Context, db *sql.DB) ([]Inhibition, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, source, cible, egales, commentaire FROM inhibitions ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Inhibition
	for rows.Next() {
		var in Inhibition
		var eg string
		if err := rows.Scan(&in.ID, &in.Source, &in.Cible, &eg, &in.Commentaire); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(eg), &in.Egales); err != nil {
			return nil, err
		}
		if in.fsource, err = LireSelecteur(in.Source); err != nil {
			return nil, err
		}
		if in.fcible, err = LireSelecteur(in.Cible); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// ListerDependances : toutes les dépendances.
func ListerDependances(ctx context.Context, db *sql.DB) ([]Dependance, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, enfant, parent, commentaire FROM dependances ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Dependance
	for rows.Next() {
		var d Dependance
		if err := rows.Scan(&d.ID, &d.Enfant, &d.Parent, &d.Commentaire); err != nil {
			return nil, err
		}
		if d.enfant, err = LireCible(d.Enfant); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SilenceLong : au-delà, un silence est signalé (page Silences, « À
// regarder » de la vue d'ensemble) : un silence oublié cache des pannes
// sans que personne ne s'en rende compte (SPEC § 224.16).
const SilenceLong = 7 * 24 * time.Hour

// Long : silence de plus de 7 jours.
func (s Silence) Long() bool { return s.Fin.Sub(s.Debut) > SilenceLong }

// Jours : durée totale du silence en jours (arrondie au jour supérieur).
func (s Silence) Jours() int {
	return int((s.Fin.Sub(s.Debut) + 24*time.Hour - 1) / (24 * time.Hour))
}
