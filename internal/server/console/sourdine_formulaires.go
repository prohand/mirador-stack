// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// Formulaires de la page « Silences et maintenances » (demande du 13/12,
// SPEC § 215) :
//   - les mêmes formulaires servent à créer et à modifier (préremplis) ;
//   - la cible se choisit sans PromQL (alerte, machines, une étiquette en
//     plus) ; le sélecteur est fabriqué par le serveur, et le mode
//     « avancé » garde la saisie libre ;
//   - « Jusqu'à » (date de fin) à la place de la durée, au choix.

// --- Cible sans PromQL ------------------------------------------------------------------

// cibleSimple : ce que l'on choisit dans les listes.
type cibleSimple struct {
	Regle string // nom de la règle ("" : toutes)
	// Machines : instance ; plusieurs : instance=~"a|b". Peut contenir
	// « site:X » / « groupe:Y » (sélecteur de machines, SPEC § 216) : seul,
	// pour une maintenance, il suit le parc ; sinon il est déplié en ses
	// machines du moment (deplierCible) avant de fabriquer le sélecteur.
	Machines []string
	// Une étiquette de plus, au besoin (ex. mesure="réseau" pour
	// « Inhabituel »).
	EtqNom, EtqValeur string
}

// A : la machine est-elle cochée ? (liste du gabarit)
func (s cibleSimple) A(m string) bool { return slices.Contains(s.Machines, m) }

// errCibleVide : rien de choisi (le silence viserait tout).
var errCibleVide = errors.New("cible : choisir au moins une alerte, une machine ou une étiquette")

// Selecteur : sélecteur d'étiquettes fabriqué, vérifié comme un sélecteur
// tapé à la main.
func (s cibleSimple) Selecteur() (string, error) {
	var parts []string
	if s.Regle != "" {
		parts = append(parts, `alertname="`+echapperPromQL(s.Regle)+`"`)
	}
	switch len(s.Machines) {
	case 0:
	case 1:
		parts = append(parts, `instance="`+echapperPromQL(s.Machines[0])+`"`)
	default:
		var alt []string
		for _, m := range s.Machines {
			alt = append(alt, regexp.QuoteMeta(m))
		}
		parts = append(parts, `instance=~"`+echapperPromQL(strings.Join(alt, "|"))+`"`)
	}
	if s.EtqNom != "" || s.EtqValeur != "" {
		if !reNomEtiquette.MatchString(s.EtqNom) {
			return "", errors.New("étiquette : nom attendu en lettres, chiffres et _ (ex. mesure)")
		}
		parts = append(parts, s.EtqNom+`="`+echapperPromQL(s.EtqValeur)+`"`)
	}
	if len(parts) == 0 {
		return "", errCibleVide
	}
	sel := "{" + strings.Join(parts, ", ") + "}"
	if _, err := notif.LireSelecteur(sel); err != nil {
		return "", err
	}
	return sel, nil
}

// Cible : comme Selecteur, mais une machine, un site ou un groupe seul
// (sans règle ni étiquette) donne « machine:NOM », « site:X » ou
// « groupe:Y » (maintenance : suit le parc ; machine : instance, host ou
// src_ip, comme avant).
func (s cibleSimple) Cible() (string, error) {
	if s.Regle == "" && s.EtqNom == "" && s.EtqValeur == "" && len(s.Machines) == 1 {
		m := s.Machines[0]
		if strings.HasPrefix(m, "site:") || strings.HasPrefix(m, "groupe:") || strings.HasPrefix(m, "machine:") {
			return m, nil
		}
		return "machine:" + m, nil
	}
	return s.Selecteur()
}

// aRaccourci : un site ou un groupe parmi les machines choisies.
func (s cibleSimple) aRaccourci() bool {
	return slices.ContainsFunc(s.Machines, func(m string) bool {
		return strings.HasPrefix(m, "site:") || strings.HasPrefix(m, "groupe:") || strings.HasPrefix(m, "machine:")
	})
}

// decomposerCible : relit une cible enregistrée dans les listes du mode
// simple ; ok = false si elle ne s'y écrit pas (site:, groupe:, regex
// libre, plusieurs étiquettes…) : mode avancé.
func decomposerCible(texte string) (cibleSimple, bool) {
	var s cibleSimple
	if n, ok := strings.CutPrefix(texte, "machine:"); ok {
		if n == "" {
			return s, false
		}
		s.Machines = []string{n}
		return s, true
	}
	// Site ou groupe entier (maintenance) : une puce « site:X » (SPEC § 216).
	for _, p := range []string{"site:", "groupe:"} {
		if n, ok := strings.CutPrefix(texte, p); ok && n != "" {
			s.Machines = []string{texte}
			return s, true
		}
	}
	ms, err := notif.LireSelecteur(texte)
	if err != nil {
		return s, false
	}
	for _, m := range ms {
		switch {
		case m.Name == "alertname" && m.Type == labels.MatchEqual && s.Regle == "":
			s.Regle = m.Value
		case m.Name == "instance" && m.Type == labels.MatchEqual && s.Machines == nil:
			s.Machines = []string{m.Value}
		case m.Name == "instance" && m.Type == labels.MatchRegexp && s.Machines == nil:
			noms, ok := alternatives(m.Value)
			if !ok {
				return s, false
			}
			s.Machines = noms
		case m.Type == labels.MatchEqual && s.EtqNom == "" && reNomEtiquette.MatchString(m.Name):
			s.EtqNom, s.EtqValeur = m.Name, m.Value
		default:
			return s, false
		}
	}
	return s, true
}

// alternatives : « a|b\.c » → [a, b.c] ; ok = false pour une vraie
// expression (.*, [0-9]…), qui reste en mode avancé.
func alternatives(re string) ([]string, bool) {
	var out []string
	for _, p := range strings.Split(re, "|") {
		n := strings.ReplaceAll(p, `\`, "")
		if n == "" || regexp.QuoteMeta(n) != p {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// lireCibleSimple : champs du mode simple d'un formulaire (machines :
// sélecteur de machines, cases et champ « coller des noms »).
func lireCibleSimple(vals url.Values) cibleSimple {
	f := func(k string) string { return strings.TrimSpace(vals.Get(k)) }
	return cibleSimple{Regle: f("c_regle"), EtqNom: f("c_etq"), EtqValeur: f("c_val"),
		Machines: lireChoixValeurs(vals, "c_machines", "c_machines_texte")}
}

// lireCibleFormulaire : cible envoyée (mode simple : fabriquée ; avancé :
// le champ tel quel). maintenance : « machine:NOM », « site:X »,
// « groupe:Y » seuls permis (ils suivent le parc) ; ailleurs, un site ou
// un groupe est déplié en ses machines du moment.
func (c *Console) lireCibleFormulaire(ctx context.Context, vals url.Values, champ string, maintenance bool) (string, error) {
	if strings.TrimSpace(vals.Get("mode_cible")) != "simple" {
		return strings.TrimSpace(vals.Get(champ)), nil
	}
	return c.cibleDepuis(ctx, lireCibleSimple(vals), maintenance)
}

// cibleDepuis : cible fabriquée d'après les listes (voir lireCibleFormulaire).
func (c *Console) cibleDepuis(ctx context.Context, s cibleSimple, maintenance bool) (string, error) {
	if maintenance {
		if x, err := s.Cible(); err != nil || !strings.Contains(x, "{") {
			return x, err
		}
	}
	if s.aRaccourci() {
		p, err := c.parcChoix(ctx)
		if err != nil {
			return "", err
		}
		s.Machines = p.deplier(s.Machines)
		if len(s.Machines) == 0 {
			return "", errors.New("cible : aucune machine dans ce site ou ce groupe")
		}
	}
	return s.Selecteur()
}

// lireDependance (SPEC § 216) : enfant (sélecteur de machines, ou
// sélecteur PromQL du champ avancé, prioritaire quand il est rempli) et
// parent (une seule machine). Un site ou un groupe seul suit le parc ;
// avec d'autres valeurs, ce sont ses machines du moment.
func (c *Console) lireDependance(ctx context.Context, vals url.Values) (enfant, parent string, err error) {
	ps := lireChoixValeurs(vals, "parent", "parent_texte")
	switch {
	case len(ps) == 0:
		return "", "", errors.New("parent : choisir une machine")
	case len(ps) > 1:
		return "", "", errors.New("parent : une seule machine")
	}
	parent = strings.TrimPrefix(ps[0], "machine:")
	if x := strings.TrimSpace(vals.Get("enfant")); x != "" {
		return x, parent, nil
	}
	s := cibleSimple{Machines: lireChoixValeurs(vals, "enfant_m", "enfant_texte")}
	if len(s.Machines) == 0 {
		return "", "", errors.New("enfant : choisir au moins une machine, un site ou un groupe")
	}
	enfant, err = c.cibleDepuis(ctx, s, true)
	return enfant, parent, err
}

// --- Durée ou date de fin ----------------------------------------------------------------

// formatChamp : valeur d'un champ datetime-local (heure de l'interface).
const formatChamp = "2006-01-02T15:04"

func valeurChamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(fuseau.Load()).Format(formatChamp)
}

// lireFenetre : début (vide = maintenant) et durée, ou date de fin
// (« Jusqu'à », prioritaire sur la durée).
func lireFenetre(f func(string) string, t time.Time) (time.Time, time.Duration, error) {
	debut, err := lireDebut(f("debut"), t)
	if err != nil {
		return t, 0, err
	}
	if s := f("fin"); s != "" {
		fin, err := time.ParseInLocation(formatChamp, s, fuseau.Load())
		if err != nil {
			return t, 0, errors.New("date de fin illisible")
		}
		if !fin.After(debut) {
			return t, 0, errors.New("la fin doit être après le début")
		}
		return debut, fin.Sub(debut), nil
	}
	d, err := alertes.LireDuree(f("duree"))
	if err != nil {
		return t, 0, err
	}
	if d <= 0 {
		return t, 0, errors.New("durée ou date de fin attendue")
	}
	return debut, time.Duration(d), nil
}

// --- Formulaires (création ou modification) ----------------------------------------------

// formSilence : formulaire « Nouveau silence » ou « Modifier ».
type formSilence struct {
	ID                                        int64 // 0 : nouveau
	Selecteur, Debut, Duree, Fin, Commentaire string
	Simple                                    cibleSimple
	Puces                                     []puceMachine // machines choisies (sélecteur)
	Avance                                    bool          // cible en mode avancé
	Ouvert                                    bool
}

// formMaintenance : formulaire « Nouvelle maintenance » ou « Modifier ».
type formMaintenance struct {
	ID                             int64
	Cible                          string
	Simple                         cibleSimple
	Puces                          []puceMachine
	Avance                         bool
	Repeter                        string // non, jour, semaine, mois
	Jours                          map[string]bool
	JourMois                       int
	De, A                          string
	Debut, Duree, Fin, Commentaire string
	Ouvert                         bool
}

// formInhibition, formDependance : modification seulement (création : le
// formulaire vide).
type formInhibition struct {
	ID                                 int64
	Source, Cible, Egales, Commentaire string
	Ouvert                             bool
	// Mode listes (SPEC § 216) ; Avance : ne s'y écrit pas.
	Simple inhibSimple
	Avance bool
}

type formDependance struct {
	ID                          int64
	Enfant, Parent, Commentaire string
	Ouvert                      bool
	// Puces de l'enfant et du parent (sélecteur de machines) ; Enfant
	// reste rempli seulement s'il ne s'écrit pas en puces (sélecteur).
	PucesEnfant, PucesParent []puceMachine
}

// formulairesNeufs : valeurs par défaut des formulaires vides.
func formulairesNeufs() (formSilence, formMaintenance, formInhibition, formDependance) {
	return formSilence{Duree: "2h"},
		formMaintenance{Repeter: "non", De: "03:00", A: "04:00", Duree: "2h", JourMois: 1, Jours: map[string]bool{}},
		formInhibition{Egales: "instance", Simple: inhibNeuve()},
		formDependance{}
}

// cibleDansForm : cible connue → mode simple si elle s'y écrit, avancé
// sinon.
func cibleDansForm(texte string) (cibleSimple, bool) {
	s, ok := decomposerCible(texte)
	return s, !ok
}

// preremplir : formulaire à ouvrir d'après l'adresse de la page :
//   - ?modifier=silence:12 (ou maintenance:, inhibition:, dependance:) ;
//   - ?alerte=ID&pour=silence|maintenance : cible de l'alerte ;
//   - ?maintenance=machine:NOM ou site:NOM (Ctrl+K, SPEC § 58).
//
// Renvoie un message d'erreur pour un élément introuvable.
func (c *Console) preremplir(ctx context.Context, d *donneesSourdine, v func(string) string, t time.Time) error {
	if m := v("maintenance"); len(m) <= 200 && (strings.HasPrefix(m, "machine:") || strings.HasPrefix(m, "site:")) {
		d.FM.Cible, d.FM.Ouvert = m, true
		d.FM.Simple, d.FM.Avance = cibleDansForm(m)
	}
	if id, err := strconv.ParseInt(v("alerte"), 10, 64); err == nil && id > 0 {
		a, err := alertes.LireAlerte(ctx, c.db, id)
		if err != nil {
			return errors.New("alerte introuvable")
		}
		sel := selecteurSilence(&a)
		if v("pour") == "maintenance" {
			d.FM.Cible, d.FM.Ouvert, d.FM.Repeter = sel, true, "semaine"
			d.FM.Simple, d.FM.Avance = cibleDansForm(sel)
			d.FM.Commentaire = a.Regle
		} else {
			d.FS.Selecteur, d.FS.Ouvert = sel, true
			d.FS.Simple, d.FS.Avance = cibleDansForm(sel)
		}
	}
	quoi, num, _ := strings.Cut(v("modifier"), ":")
	id, err := strconv.ParseInt(num, 10, 64)
	if quoi == "" || err != nil {
		return nil
	}
	d.Modif = quoi + ":" + num
	switch quoi {
	case "silence":
		s, err := notif.LireSilence(ctx, c.db, id, t)
		if err != nil {
			return err
		}
		d.FS = formSilence{ID: s.ID, Selecteur: s.Selecteur, Debut: valeurChamp(s.Debut), Fin: valeurChamp(s.Fin),
			Commentaire: s.Commentaire, Ouvert: true}
		d.FS.Simple, d.FS.Avance = cibleDansForm(s.Selecteur)
	case "maintenance":
		m, err := notif.LireMaintenance(ctx, c.db, id)
		if err != nil {
			return err
		}
		if !maintenanceModifiable(m) {
			return errors.New("fenêtre de plus de 24 h : à modifier avec la commande « maintenance »")
		}
		f := formMaintenance{ID: m.ID, Cible: m.Cible, Commentaire: m.Commentaire, Ouvert: true, Jours: map[string]bool{},
			Repeter: "non", De: "03:00", A: "04:00", JourMois: 1}
		f.Simple, f.Avance = cibleDansForm(m.Cible)
		if r := m.Recurrence; r != nil {
			f.Repeter = r.Rythme
			if f.Repeter == "" {
				f.Repeter = "semaine"
			}
			for _, j := range r.Jours {
				f.Jours[j] = true
			}
			if r.JourMois > 0 {
				f.JourMois = r.JourMois
			}
			f.De = r.Heure
			if h, err := time.Parse("15:04", r.Heure); err == nil {
				f.A = h.Add(time.Duration(r.Duree)).Format("15:04")
			}
		} else {
			f.Debut, f.Fin = valeurChamp(m.Debut), valeurChamp(m.Fin)
		}
		d.FM = f
	case "inhibition":
		for _, in := range d.Inhibitions {
			if in.ID == id {
				d.FI = formInhibition{ID: in.ID, Source: in.Source, Cible: in.Cible, Egales: strings.Join(in.Egales, ", "),
					Commentaire: in.Commentaire, Ouvert: true}
				var ok bool
				d.FI.Simple, ok = decomposerInhibition(in.Source, in.Cible, in.Egales)
				d.FI.Avance = !ok
				return nil
			}
		}
		return notif.ErrIntrouvable
	case "dependance":
		for _, x := range d.Dependances {
			if x.ID == id {
				d.FD = formDependance{ID: x.ID, Enfant: x.Enfant, Parent: x.Parent, Commentaire: x.Commentaire, Ouvert: true}
				return nil
			}
		}
		return notif.ErrIntrouvable
	default:
		d.Modif = ""
	}
	return nil
}

// maintenanceModifiable : le formulaire sait-il la réécrire telle quelle ?
// Une récurrente de 24 h ou plus (posée par la commande) ne s'écrit pas
// en « de … à … » : pas de bouton « Modifier » (elle serait raccourcie).
func maintenanceModifiable(m notif.Maintenance) bool {
	return m.Recurrence == nil || time.Duration(m.Recurrence.Duree) < 24*time.Hour
}

// --- Aperçu : alertes en cours touchées --------------------------------------------------

// apercuMax : alertes listées au plus (les autres sont comptées).
const apercuMax = 20

type alerteApercu struct {
	Lien  string `json:"lien"`
	Texte string `json:"texte"`
}

type reponseApercu struct {
	Cible   string         `json:"cible,omitempty"`
	Erreur  string         `json:"erreur,omitempty"`
	Texte   string         `json:"texte"`
	Alertes []alerteApercu `json:"alertes"`
	Plus    string         `json:"plus,omitempty"`
	// Inhibition (SPEC § 216) : source et étiquettes égales fabriquées.
	Source string `json:"source,omitempty"`
	Egales string `json:"egales,omitempty"`
}

// apercuSourdine (GET /mute/preview, admin) : cible fabriquée (mode
// simple) et alertes en cours qu'elle toucherait. Lecture seule ; appelé
// par le script à chaque changement de la cible.
func (c *Console) apercuSourdine(q *req) {
	v := q.r.URL.Query()
	if v.Get("pour") == "inhibition" {
		c.apercuInhibition(q, v)
		return
	}
	maintenance := v.Get("pour") == "maintenance"
	champ := "selecteur"
	if maintenance {
		champ = "cible"
	}
	var rep reponseApercu
	cible, err := c.lireCibleFormulaire(q.r.Context(), v, champ, maintenance)
	if err == nil && cible == "" {
		err = errCibleVide
	}
	if err == nil {
		rep.Cible = cible
		var actives []alertes.Alerte
		if c.opt.Alertes != nil {
			actives = c.opt.Alertes.EnCours()
		}
		var touchees []alertes.Alerte
		if touchees, err = notif.Viser(q.r.Context(), c.db, cible, !maintenance, actives); err == nil {
			switch len(touchees) {
			case 0:
				rep.Texte = q.T("Aucune alerte en cours ne correspond (la cible vaudra pour les alertes à venir).")
			case 1:
				rep.Texte = q.T("Touche 1 alerte en cours :")
			default:
				rep.Texte = q.Tf("Touche %d alertes en cours :", len(touchees))
			}
			for i, a := range touchees {
				if i == apercuMax {
					rep.Plus = q.Tf("+ %d autres", len(touchees)-apercuMax)
					break
				}
				t := a.Regle
				if m := a.Machine(); m != "" {
					t += " — " + m
				}
				rep.Alertes = append(rep.Alertes, alerteApercu{Lien: "/alerts/" + strconv.FormatInt(a.ID, 10), Texte: t})
			}
		}
	}
	switch {
	case errors.Is(err, errCibleVide):
		// Formulaire tout juste ouvert : une invitation, pas une erreur.
		rep = reponseApercu{Texte: q.T("Choisir une alerte, une machine ou une étiquette : les alertes en cours touchées s'afficheront ici.")}
	case err != nil:
		rep = reponseApercu{Erreur: i18n.Message(q.l, err.Error())}
	}
	q.w.Header().Set("Content-Type", "application/json; charset=utf-8")
	q.w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(q.w).Encode(rep)
}
