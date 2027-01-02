// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/sauvegarde"
)

// Journal d'événements (SPEC § 53, idée reprise de New Relic) : tout ce qui
// s'est passé, dans l'ordre, lu dans les tables existantes (rien de plus en
// base) : alertes (début et fin), changements, maintenances, réglages
// (audit), sauvegardes, notes d'incident. Un seul point d'entrée
// (journalEvenements) pour la page Événements, la frise des incidents et
// les repères des courbes.

// Types d'événement.
const (
	evAlerte      = "alerte"
	evResolu      = "resolu"
	evSonde       = "sonde"
	evChangement  = "changement"
	evMaintenance = "maintenance"
	evReglage     = "reglage"
	evSauvegarde  = "sauvegarde"
	evNote        = "note"
	evCarnet      = "intervention" // carnet d'une machine (SPEC § 498)
	evPanne       = "panne"        // vue tout de suite par l'agent (SPEC § 98)
)

// titresEvenements : libellé et couleur de la puce de chaque type.
var titresEvenements = map[string][2]string{
	evAlerte: {"Alerte", "c-al"}, evResolu: {"Résolu", "c-ok"}, evSonde: {"Sonde", "c-so"},
	evChangement: {"Changement", "c-ch"}, evMaintenance: {"Maintenance", "c-ma"}, evReglage: {"Réglage", "c-av"},
	evSauvegarde: {"Sauvegarde", "c-ok"}, evNote: {"Note", "c-lg"}, evCarnet: {"Intervention", "c-lg"}, evPanne: {"Panne", "c-al"},
}

// evenement : une ligne du journal.
type evenement struct {
	Le                 time.Time
	Type               string
	Gravite            string // critical, warning… (alertes)
	Texte, Objet, Lien string
	Machine            string // pour le filtre (vide : général)
	Auto               bool   // réglage fait par mirador lui-même
	Qui                string // auteur d'un réglage
	// tr : de quoi réécrire Texte dans une autre langue (SPEC § 159).
	tr texteEv
}

// Ou : colonne de droite de la page. Un réglage dit déjà son objet dans sa
// phrase, une maintenance sa cible : seule leur machine est montrée, jamais
// « machine:2 », « site:maison » ni un numéro (SPEC § 567).
func (e evenement) Ou() string {
	if e.Machine != "" || e.Type == evReglage || e.Type == evMaintenance {
		return e.Machine
	}
	return e.Objet
}

// cibleEnMots : « machine:nas » devient « nas », « site:maison » « site maison ».
func cibleEnMots(cible string) string {
	if s, ok := strings.CutPrefix(cible, "machine:"); ok {
		return s
	}
	if s, ok := strings.CutPrefix(cible, "site:"); ok {
		return "site " + s
	}
	return cible
}

// Titre et Classe : pour l'affichage.
func (e evenement) Titre() string  { return titresEvenements[e.Type][0] }
func (e evenement) Classe() string { return titresEvenements[e.Type][1] }

// Traduction du journal (SPEC § 159) : le texte d'un événement mêle des
// morceaux écrits par mirador (« terminée », « Maintenance de ») et des
// données (noms, commentaires). On garde le modèle français et ses valeurs
// pour le réécrire en anglais ; Texte reste en français (filtres, repères
// des courbes).

// texteEv : modèle français (%s) et ses valeurs. Tableaux de taille fixe :
// evenement reste comparable (fusionnerEvenements s'en sert comme clé).
type texteEv struct {
	modele string
	n      int
	v      [4]string
	sorte  [4]byte // 0 : donnée telle quelle ; 'm' : texte de mirador (traduit) ; 'v' : valeur mise en forme ; 'a' : phrase d'audit
	// audit : code d'action et objet d'une phrase d'audit (sorte 'a'),
	// réécrite par phraseAuditL dans l'autre langue.
	audit [2]string
}

// valEv : une valeur d'un modèle et sa sorte.
type valEv struct {
	s     string
	sorte byte
	audit [2]string
}

// donnee, texteMirador, valeurFr : les trois sortes de valeurs.
func donnee(s string) valEv       { return valEv{s: s} }
func texteMirador(s string) valEv { return valEv{s: s, sorte: 'm'} }
func valeurFr(s string) valEv     { return valEv{s: s, sorte: 'v'} }

// phraseAuditEv : phrase d'audit (texte français déjà écrit, code
// d'action et objet pour la réécrire dans une autre langue).
func phraseAuditEv(fr, action, objet string) valEv {
	return valEv{s: fr, sorte: 'a', audit: [2]string{action, objet}}
}

// nouveauTexteEv : modèle et valeurs (4 au plus).
func nouveauTexteEv(modele string, vals ...valEv) texteEv {
	t := texteEv{modele: modele, n: len(vals)}
	for i, x := range vals {
		t.v[i], t.sorte[i] = x.s, x.sorte
		if x.sorte == 'a' {
			t.audit = x.audit
		}
	}
	return t
}

// texte : le texte dans la langue demandée (le français : tel quel).
func (t texteEv) texte(l i18n.Langue) string {
	args := make([]any, t.n)
	for i := 0; i < t.n; i++ {
		switch {
		case l == i18n.EN && t.sorte[i] == 'm':
			args[i] = i18n.Message(l, t.v[i])
		case l == i18n.EN && t.sorte[i] == 'v':
			args[i] = i18n.Valeur(l, t.v[i])
		case l == i18n.EN && t.sorte[i] == 'a':
			args[i] = phraseAuditL(l, t.audit[0], t.audit[1])
		default:
			args[i] = t.v[i]
		}
	}
	modele := t.modele
	if l == i18n.EN {
		if modele == modeleDeuxPoints {
			modele = "%s: %s" // ponctuation seule, pas une phrase à traduire
		} else {
			modele = i18n.T(l, modele)
		}
	}
	return fmt.Sprintf(modele, args...)
}

// modeleDeuxPoints : « titre : détail ».
const modeleDeuxPoints = "%s : %s"

// avecTexte : l'événement avec son texte (français) et son modèle.
func (e evenement) avecTexte(t texteEv) evenement {
	e.Texte, e.tr = t.texte(i18n.FR), t
	return e
}

// TexteL : texte de l'événement dans une langue.
func (e evenement) TexteL(l i18n.Langue) string {
	if l != i18n.EN {
		return e.Texte
	}
	if e.tr.modele == "" {
		return i18n.Message(l, e.Texte)
	}
	return e.tr.texte(l)
}

// traduireEvenements : textes et titres des événements dans une langue
// (page Événements, frise d'un incident ; à appeler aussi par les autres
// pages qui montrent le journal).
func traduireEvenements(l i18n.Langue, evs []evenement) []evenement {
	if l != i18n.EN {
		return evs
	}
	out := make([]evenement, len(evs))
	for i, e := range evs {
		e.Texte = e.TexteL(l)
		if e.Objet == "serveur" {
			e.Objet = i18n.T(l, "serveur")
		}
		out[i] = e
	}
	return out
}

// filtreEvenements : machine (vide : toutes), types (vide : tous).
type filtreEvenements struct {
	Debut, Fin time.Time
	Machine    string
	Types      map[string]bool
	SansAuto   bool
	Max        int
	// Cite : seulement les événements dont le texte cite ce nom (fiche d'un
	// élément, « element= » de la page). Filtré aussi dans les requêtes,
	// avant la limite (relecture du 21/11).
	Cite string
	// Admin : le contenu des actions réservées aux administrateurs est
	// montré (audit_reserve.go). Faux par défaut : masqué.
	Admin bool
	// Garde : choix en plus, fait avant la limite. Peut être nil.
	Garde func(evenement) bool
}

func (f filtreEvenements) veut(e evenement) bool {
	if f.Garde != nil && !f.Garde(e) {
		return false
	}
	if f.Machine != "" && e.Machine != f.Machine {
		return false
	}
	if len(f.Types) > 0 && !f.Types[e.Type] {
		return false
	}
	if f.Cite != "" && !strings.Contains(e.Texte, f.Cite) {
		return false
	}
	return !(f.SansAuto && e.Auto)
}

// journalEvenements : événements de la période, les plus récents d'abord.
func (c *Console) journalEvenements(ctx context.Context, f filtreEvenements) []evenement {
	if f.Max <= 0 {
		f.Max = 500
	}
	var out []evenement
	ajouter := func(e evenement) {
		if !e.Le.Before(f.Debut) && !e.Le.After(f.Fin) && f.veut(e) {
			out = append(out, e)
		}
	}
	// Filtre machine appliqué dans la requête, avant la limite (relecture
	// du 21/11 : sinon, sur un parc chargé, les événements d'une machine
	// calme étaient coupés par ceux des autres).
	sqlAlerte, sqlChgt := "", ""
	argsAlerte := []any{f.Debut.UnixMilli(), f.Fin.UnixMilli(), f.Debut.UnixMilli(), f.Fin.UnixMilli()}
	argsChgt := []any{f.Debut.Unix(), f.Fin.Unix()}
	if f.Machine != "" {
		sqlAlerte = ` AND ` + alertes.ExprMachine + ` = ?` // même écriture que l'index (SPEC § 625)
		argsAlerte = append(argsAlerte, f.Machine)
		sqlChgt = ` AND machine = ?`
		argsChgt = append(argsChgt, f.Machine)
	}
	// Tri grossier dans la requête (LIKE, sans casse) ; le tri exact se
	// fait sur le texte final (veut).
	sqlAuditCite, argsAuditCite := "", []any{}
	if f.Cite != "" {
		m := "%" + echapperLike(f.Cite) + "%"
		sqlAlerte += ` AND (resume LIKE ? ESCAPE '\' OR regle LIKE ? ESCAPE '\' OR etiquettes LIKE ? ESCAPE '\')`
		argsAlerte = append(argsAlerte, m, m, m)
		sqlChgt += ` AND (detail LIKE ? ESCAPE '\' OR machine LIKE ? ESCAPE '\' OR type LIKE ? ESCAPE '\')`
		argsChgt = append(argsChgt, m, m, m)
		objet := `objet LIKE ? ESCAPE '\'`
		if !f.Admin {
			objet = "(NOT " + condAuditReserve + " AND " + objet + ")"
		}
		sqlAuditCite = ` AND (` + objet + ` OR action LIKE ? ESCAPE '\' OR qui LIKE ? ESCAPE '\')`
		argsAuditCite = append(argsAuditCite, m, m, m)
	}
	// Types voulus : aussi dans la requête, avant la limite (revue du 02/01 :
	// les sondes étaient coupées par les autres alertes).
	veut := func(typ string) bool { return len(f.Types) == 0 || f.Types[typ] }
	if len(f.Types) > 0 {
		sqlAlerte += ` AND (active_le BETWEEN ? AND ? AND (regle GLOB 'Sonde*' AND ? OR regle NOT GLOB 'Sonde*' AND ?) OR fin BETWEEN ? AND ? AND ?)`
		argsAlerte = append(argsAlerte, f.Debut.UnixMilli(), f.Fin.UnixMilli(), veut(evSonde), veut(evAlerte), f.Debut.UnixMilli(), f.Fin.UnixMilli(), veut(evResolu))
	}
	ordre := "active_le"
	if !veut(evSonde) && !veut(evAlerte) { // les fins seules : les plus récentes
		ordre = "fin"
	}
	// Alertes : début (passage en alerte) et fin.
	if rows, err := c.db.QueryContext(ctx, `SELECT id, regle, etiquettes, gravite, active_le, fin, resume FROM alertes
		WHERE active_le > 0 AND (active_le BETWEEN ? AND ? OR fin BETWEEN ? AND ?)`+sqlAlerte+` ORDER BY `+ordre+` DESC LIMIT ?`,
		append(argsAlerte, 4*f.Max)...); err == nil {
		for rows.Next() {
			var id, active, fin int64
			var regle, etq, gravite, resume string
			if rows.Scan(&id, &regle, &etq, &gravite, &active, &fin, &resume) != nil {
				continue
			}
			var e map[string]string
			_ = json.Unmarshal([]byte(etq), &e)
			machine := e["instance"]
			if machine == "" {
				machine = e["host"]
			}
			typ := evAlerte
			if strings.HasPrefix(regle, "Sonde") {
				typ = evSonde
			}
			texte := nouveauTexteEv("%s", texteMirador(libelleRegle(regle)))
			if resume != "" {
				texte = nouveauTexteEv("%s — %s", texteMirador(libelleRegle(regle)), texteMirador(resume))
			}
			lien := "/alerts/" + strconv.FormatInt(id, 10)
			ajouter(evenement{Le: time.UnixMilli(active), Type: typ, Gravite: gravite, Objet: machine, Lien: lien, Machine: machine}.avecTexte(texte))
			if fin > 0 {
				ajouter(evenement{Le: time.UnixMilli(fin), Type: evResolu, Objet: machine, Lien: lien, Machine: machine}.avecTexte(
					nouveauTexteEv("%s : terminée (%s)", texteMirador(libelleRegle(regle)), valeurFr(dureeLisible(time.Duration(fin-active)*time.Millisecond)))))
			}
		}
		c.lectureIncomplete(rows.Err(), "journalEvenements")
		_ = rows.Close()
	}
	// Pannes vues tout de suite par l'agent (SPEC § 98).
	if ps, err := flotte.ListerPannes(ctx, c.db, f.Machine, f.Debut, f.Fin, f.Max); err == nil {
		for _, p := range ps {
			gravite := "critical"
			if p.Type == protocole.EvenementServiceRetour {
				gravite = "" // retour à la normale (SPEC § 127) : pas une panne
			}
			ajouter(evenement{Le: p.Le, Type: evPanne, Gravite: gravite, Objet: p.Machine,
				Lien: "/machines/" + url.PathEscape(p.Machine), Machine: p.Machine}.avecTexte(textePanneEv(p)))
		}
	}
	// Changements repérés (SPEC § 47).
	if rows, err := c.db.QueryContext(ctx, `SELECT machine, le, type, detail FROM changements WHERE le BETWEEN ? AND ?`+sqlChgt+` ORDER BY le DESC LIMIT ?`,
		append(argsChgt, f.Max)...); err == nil {
		for rows.Next() {
			var x changements.Changement
			var le int64
			if rows.Scan(&x.Machine, &le, &x.Type, &x.Detail) != nil {
				continue
			}
			x.Le = time.Unix(le, 0)
			ajouter(evenement{Le: x.Le, Type: evChangement, Objet: x.Machine,
				Lien: "/machines/" + url.PathEscape(x.Machine) + "#changements", Machine: x.Machine}.avecTexte(
				nouveauTexteEv(modeleDeuxPoints, texteMirador(changements.Titre(x.Type)), texteMirador(x.Resume()))))
		}
		c.lectureIncomplete(rows.Err(), "journalEvenements")
		_ = rows.Close()
	}
	// Carnet d'interventions (SPEC § 498).
	if len(f.Types) == 0 || f.Types[evCarnet] {
		is, err := flotte.Interventions(ctx, c.db, f.Machine, f.Debut, f.Fin, 2*f.Max)
		c.lectureIncomplete(err, "journalEvenements")
		for _, i := range is {
			ajouter(evenement{Le: i.Le, Type: evCarnet, Objet: i.Machine, Lien: "/machines/" + url.PathEscape(i.Machine) + "#carnet", Machine: i.Machine}.avecTexte(
				nouveauTexteEv("%s (%s)", donnee(i.Texte), donnee(strings.TrimPrefix(i.Qui, "web:")))))
		}
	}
	// Maintenances déclarées (début).
	if rows, err := c.db.QueryContext(ctx, `SELECT cible, debut, fin, auteur, commentaire FROM maintenances WHERE recurrence = '' AND debut BETWEEN ? AND ?`,
		f.Debut.Unix(), f.Fin.Unix()); err == nil {
		for rows.Next() {
			var cible, auteur, com string
			var d, fi int64
			if rows.Scan(&cible, &d, &fi, &auteur, &com) != nil {
				continue
			}
			machine := strings.TrimPrefix(cible, "machine:")
			if machine == cible {
				machine = ""
			}
			jusqua := time.Unix(fi, 0).In(fuseau.Load()).Format("02/01 15:04")
			texte := nouveauTexteEv("Maintenance de %s jusqu'à %s (%s)", donnee(cibleEnMots(cible)), donnee(jusqua), donnee(auteur))
			if com != "" {
				texte = nouveauTexteEv("Maintenance de %s jusqu'à %s (%s) : %s", donnee(cibleEnMots(cible)), donnee(jusqua), donnee(auteur), donnee(com))
			}
			ajouter(evenement{Le: time.Unix(d, 0), Type: evMaintenance, Objet: cible, Lien: "/mute", Machine: machine}.avecTexte(texte))
		}
		c.lectureIncomplete(rows.Err(), "journalEvenements")
		_ = rows.Close()
	}
	// Réglages (audit) ; machine retrouvée par « machine:ID » ou par le nom.
	noms := map[string]string{}
	if rows, err := c.db.QueryContext(ctx, `SELECT id, nom FROM machines`); err == nil {
		for rows.Next() {
			var id int64
			var nom string
			if rows.Scan(&id, &nom) == nil {
				noms["machine:"+strconv.FormatInt(id, 10)] = nom
				noms[nom] = nom
			}
		}
		c.lectureIncomplete(rows.Err(), "journalEvenements")
		_ = rows.Close()
	}
	sqlAudit, argsAudit := "", []any{f.Debut.Unix(), f.Fin.Unix()}
	if f.Machine != "" {
		// Objet « machine:ID … » ou « nom … » (premier mot).
		var ids []string
		for k, v := range noms {
			if v == f.Machine && k != v {
				ids = append(ids, k)
			}
		}
		sqlAudit = ` AND (objet = ? OR objet LIKE ? ESCAPE '\'`
		argsAudit = append(argsAudit, f.Machine, echapperLike(f.Machine)+" %")
		for _, id := range ids {
			sqlAudit += ` OR objet = ? OR objet LIKE ? ESCAPE '\'`
			argsAudit = append(argsAudit, id, echapperLike(id)+" %")
		}
		sqlAudit += `)`
	}
	// Réglages automatiques écartés avant la limite : ils prenaient la place
	// des réglages faits à la main.
	if f.SansAuto {
		sqlAudit += ` AND qui NOT IN ('mirador', 'auto')`
	}
	sqlAudit += ` AND action != 'machine_carnet'` // déjà dit par l'intervention
	sqlAudit += sqlAuditCite
	argsAudit = append(argsAudit, argsAuditCite...)
	if rows, err := c.db.QueryContext(ctx, `SELECT le, qui, action, objet FROM audit WHERE le BETWEEN ? AND ?`+sqlAudit+` ORDER BY le DESC LIMIT ?`, // #nosec G202 -- morceaux SQL fixes, valeurs en paramètres
		append(argsAudit, 2*f.Max)...); err == nil {
		for rows.Next() {
			var le int64
			var qui, action, objet string
			if rows.Scan(&le, &qui, &action, &objet) != nil {
				continue
			}
			if !f.Admin {
				l := ligneAudit{Action: action, Objet: objet}
				masquerLigneAudit(&l)
				objet = l.Objet
			}
			machine := noms[strings.SplitN(objet, " ", 2)[0]]
			phrase := phraseAuditEv(remplacerPortees(phraseAudit(action, objet), noms), action, remplacerPortees(objet, noms))
			texte, auto := nouveauTexteEv("%s", phrase), qui == "mirador" || qui == "auto"
			qui = strings.TrimPrefix(qui, "web:")
			if qui != "" {
				texte = nouveauTexteEv("%s (%s)", phrase, donnee(qui))
			}
			ajouter(evenement{Le: time.Unix(le, 0), Type: evReglage, Objet: objet, Lien: "/audit", Machine: machine,
				Auto: auto, Qui: qui}.avecTexte(texte))
		}
		c.lectureIncomplete(rows.Err(), "journalEvenements")
		_ = rows.Close()
	}
	// Sauvegardes.
	if h, err := sauvegarde.Historique(ctx, c.db, 60); err == nil {
		for _, s := range h {
			if s.Fin == 0 {
				continue
			}
			texte := nouveauTexteEv("Sauvegarde réussie (%s)", valeurFr(tailleLisible(s.Taille)))
			if s.Statut != "ok" {
				texte = nouveauTexteEv("Sauvegarde en échec : %s", texteMirador(s.Erreur))
			}
			ajouter(evenement{Le: time.Unix(s.Fin, 0), Type: evSauvegarde, Objet: "serveur", Lien: "/settings/backups"}.avecTexte(texte))
		}
	}
	// Notes d'incident (SPEC § 54).
	if rows, err := c.db.QueryContext(ctx, `SELECT incident, le, qui, texte FROM notes_incidents WHERE le BETWEEN ? AND ?`, f.Debut.Unix(), f.Fin.Unix()); err == nil {
		for rows.Next() {
			var inc, le int64
			var qui, txt string
			if rows.Scan(&inc, &le, &qui, &txt) == nil {
				ajouter(evenement{Le: time.Unix(le, 0), Type: evNote,
					Objet: "incident " + strconv.FormatInt(inc, 10), Lien: "/incidents/" + strconv.FormatInt(inc, 10)}.avecTexte(
					nouveauTexteEv("%s : « %s »", donnee(strings.TrimPrefix(qui, "web:")), donnee(txt))))
			}
		}
		c.lectureIncomplete(rows.Err(), "journalEvenements")
		_ = rows.Close()
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Le.After(out[j].Le) })
	if len(out) > f.Max {
		out = out[:f.Max]
	}
	return out
}

// --- Page « Événements » --------------------------------------------------------------

type jourEvenements struct {
	Titre  string
	Lignes []ligneEvenement
}

// ligneEvenement : un événement, ou des réglages qui se suivent réunis en une
// ligne à déplier (SPEC § 567), le plus récent d'abord.
type ligneEvenement struct {
	evenement
	Groupe []evenement
}

// reglagesReunis : à partir de ce nombre, les réglages qui se suivent sont
// réunis : une séance de réglages cachait les pannes du jour.
const reglagesReunis = 3

// reunirReglages : les lignes d'un jour, réglages voisins réunis.
func reunirReglages(evs []evenement) []ligneEvenement {
	var out []ligneEvenement
	for i := 0; i < len(evs); {
		j := i
		for j < len(evs) && evs[j].Type == evReglage {
			j++
		}
		if j-i >= reglagesReunis {
			out = append(out, ligneEvenement{evenement: evs[i], Groupe: evs[i:j]})
			i = j
			continue
		}
		out = append(out, ligneEvenement{evenement: evs[i]})
		i++
	}
	return out
}

// Premier : le plus ancien réglage du groupe.
func (l ligneEvenement) Premier() evenement { return l.Groupe[len(l.Groupe)-1] }

// Auteurs : qui a fait les réglages du groupe, sans doublon.
func (l ligneEvenement) Auteurs() string {
	var noms []string
	for _, e := range l.Groupe {
		if e.Qui != "" && !slices.Contains(noms, e.Qui) {
			noms = append(noms, e.Qui)
		}
	}
	return strings.Join(noms, ", ")
}

type donneesEvenements struct {
	Jours         []jourEvenements
	Machines      []string
	Machine, Type string
	Periode       string
	SansAuto      bool
	Types         [][2]string // code, titre
	Total         int
	Coupe         bool   // liste coupée à maxEvenementsPage
	Element       string // événements qui citent cet élément (fiches, § 68)
	FiltreSur     filtreSur
}

// maxEvenementsPage : lignes montrées sur la page.
const maxEvenementsPage = 500

func (c *Console) pageEvenements(q *req) {
	ctx := q.r.Context()
	v := q.r.URL.Query()
	d := donneesEvenements{Machine: v.Get("machine"), Type: v.Get("type"), Periode: v.Get("periode"), SansAuto: v.Get("auto") != "1"}
	duree := 7 * 24 * time.Hour
	switch d.Periode {
	case "24h":
		duree = 24 * time.Hour
	case "30j":
		duree = 30 * 24 * time.Hour
	default:
		d.Periode = "7j"
	}
	f := filtreEvenements{Debut: q.t.Add(-duree), Fin: q.t, Machine: d.Machine, SansAuto: d.SansAuto, Admin: q.admin(), Max: maxEvenementsPage + 1}
	if d.Type != "" {
		f.Types = map[string]bool{d.Type: true}
		if d.Type == evAlerte {
			f.Types[evResolu] = true
		}
	}
	if d.Element = strings.TrimSpace(v.Get("element")); d.Element != "" && len(d.Element) <= 200 {
		f.Cite = d.Element
		d.FiltreSur = filtreSur{q.Tf("« %s »", d.Element), "/events"}
	} else {
		d.Element = ""
	}
	evs := traduireEvenements(q.l, c.journalEvenements(ctx, f))
	// Un événement demandé en plus : il dit que la liste est coupée.
	if d.Coupe = len(evs) > maxEvenementsPage; d.Coupe {
		evs = evs[:maxEvenementsPage]
	}
	d.Total = len(evs)
	loc := fuseau.Load()
	// Réglages demandés (type choisi) ou élément précis : rien n'est réuni.
	reunir := d.Type != evReglage && d.Element == ""
	for i := 0; i < len(evs); {
		titre, j := jourLisibleL(q.l, evs[i].Le.In(loc), q.t.In(loc)), i+1
		for j < len(evs) && jourLisibleL(q.l, evs[j].Le.In(loc), q.t.In(loc)) == titre {
			j++
		}
		jour := jourEvenements{Titre: titre}
		if reunir {
			jour.Lignes = reunirReglages(evs[i:j])
		} else {
			for _, e := range evs[i:j] {
				jour.Lignes = append(jour.Lignes, ligneEvenement{evenement: e})
			}
		}
		d.Jours = append(d.Jours, jour)
		i = j
	}
	if rows, err := c.db.QueryContext(ctx, `SELECT nom FROM machines WHERE statut = 'approuvee' ORDER BY nom`); err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				d.Machines = append(d.Machines, n)
			}
		}
		c.lectureIncomplete(rows.Err(), "pageEvenements")
		_ = rows.Close()
	}
	for _, t := range []string{evAlerte, evSonde, evPanne, evChangement, evMaintenance, evReglage, evSauvegarde, evCarnet, evNote} {
		d.Types = append(d.Types, [2]string{t, titresEvenements[t][0]})
	}
	c.rendre(q, "evenements", "Événements", "alertes", d)
}

// jourLisibleL : « Aujourd'hui · mercredi 18/11 », « Hier · … », « lundi
// 16/11 », dans une langue (anglais : « Today · Wednesday 18/11 »).
func jourLisibleL(l i18n.Langue, t, maintenant time.Time) string {
	jours := []string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"}
	if l == i18n.EN {
		jours = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	}
	s := jours[t.Weekday()] + " " + t.Format("02/01")
	a, b := t.Format("2006-01-02"), maintenant.Format("2006-01-02")
	switch {
	case a == b:
		return i18n.T(l, "Aujourd'hui") + " · " + s
	case a == maintenant.AddDate(0, 0, -1).Format("2006-01-02"):
		return i18n.T(l, "Hier") + " · " + s
	}
	return majusculeDebut(s)
}

// textePanneL : « nginx.service est passé en échec », « processus tué faute de mémoire (1) », dans une langue.
func textePanneL(l i18n.Langue, p flotte.Panne) string { return textePanneEv(p).texte(l) }

// textePanneEv : modèle du texte d'une panne et ses valeurs.
func textePanneEv(p flotte.Panne) texteEv {
	switch p.Type {
	case protocole.EvenementService:
		return nouveauTexteEv("%s est passé en échec (vu par l'agent en direct)", donnee(p.Objet))
	case protocole.EvenementServiceRetour:
		// « nginx.service de nouveau actif (vu par l'agent en direct) » : le
		// texte de l'agent et la fin sont traduits à part.
		return nouveauTexteEv("%s %s%s", donnee(p.Objet), texteMirador(p.Texte), texteMirador(" (vu par l'agent en direct)"))
	case protocole.EvenementOOM:
		return nouveauTexteEv("Processus tué faute de mémoire : %s", donnee(p.Texte))
	case protocole.EvenementSSH:
		return nouveauTexteEv("Connexion SSH depuis une adresse nouvelle : %s (%s)", donnee(p.Objet), donnee(p.Texte))
	case protocole.EvenementDocker: // SPEC § 185
		switch {
		case p.Texte == protocole.TexteDockerOOM:
			return nouveauTexteEv("Conteneur %s tué faute de mémoire (vu par l'agent en direct)", donnee(p.Objet))
		case p.Texte == protocole.TexteDockerMalade:
			return nouveauTexteEv("Conteneur %s : test de santé en échec (vu par l'agent en direct)", donnee(p.Objet))
		case strings.HasPrefix(p.Texte, protocole.PrefixeDockerCode):
			return nouveauTexteEv("Conteneur %s arrêté, code de sortie %s (vu par l'agent en direct)", donnee(p.Objet),
				donnee(strings.TrimPrefix(p.Texte, protocole.PrefixeDockerCode)))
		}
		return nouveauTexteEv("Conteneur %s : %s (vu par l'agent en direct)", donnee(p.Objet), donnee(p.Texte))
	}
	return nouveauTexteEv("%s %s", donnee(p.Type), donnee(p.Objet))
}

// echapperLike protège %, _ et \ d'un texte pour « LIKE … ESCAPE '\' ».
func echapperLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

// fusionnerEvenements : deux listes (les plus récents d'abord), sans
// doublon, max éléments au plus.
func fusionnerEvenements(a, b []evenement, max int) []evenement {
	vus := map[evenement]bool{}
	var out []evenement
	for _, e := range append(append([]evenement{}, a...), b...) {
		if !vus[e] {
			vus[e] = true
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Le.After(out[j].Le) })
	if len(out) > max {
		out = out[:max]
	}
	return out
}
