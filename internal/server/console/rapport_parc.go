// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
)

// Page « Rapport du mois » (SPEC § 495) : le mois de tout le parc sur une
// page à imprimer. Le mois en cours est calculé à l'ouverture ; un mois fini
// est écrit une fois, au début du suivant, et ne change plus : l'état des
// disques et des mises à jour ce jour-là ne se relit pas après coup.

const (
	cheminRapportParc = "/monthly-report"
	maxLignesParc     = 60 // par liste gardée
	delaiFigerParc    = 28 * unJour
)

type dispoRapport struct {
	Nom     string  `json:"nom"`
	Sonde   bool    `json:"sonde,omitempty"`
	Atteint float64 `json:"atteint"`
	Arret   int64   `json:"arret"` // s
	Coupes  int     `json:"coupes"`
	Sous    bool    `json:"sous,omitempty"` // sous son objectif
}

type compteRapport struct {
	Nom string `json:"nom"`
	N   int    `json:"n"`
}

type alerteRapport struct {
	Regle   string `json:"regle"`
	Machine string `json:"machine,omitempty"`
	Duree   int64  `json:"duree"` // s
	Grave   bool   `json:"grave,omitempty"`
}

type disqueRapport struct {
	Machine string         `json:"machine"`
	Nom     string         `json:"nom"`
	Etat    string         `json:"etat"`
	Raisons []raisonDisque `json:"raisons,omitempty"`
}

type pleinRapport struct {
	Machine string `json:"machine"`
	Montage string `json:"montage"`
	Jours   int    `json:"jours"`
}

type lienRapport struct {
	Site   string  `json:"site"`
	Etat   string  `json:"etat"`
	Perte  float64 `json:"perte"`
	Coupe  int64   `json:"coupe"` // s
	Heures int     `json:"heures"`
}

type finRapport struct {
	Genre   string `json:"genre"`
	Machine string `json:"machine,omitempty"`
	Nom     string `json:"nom,omitempty"`
	Le      string `json:"le"` // AAAA-MM-JJ
}

type rapportParc struct {
	Mois string `json:"mois"`
	Fini bool   `json:"fini,omitempty"`

	Machines int            `json:"machines"`
	Sondes   int            `json:"sondes"`
	Dispo    float64        `json:"dispo"` // moyenne des machines, en %
	Arret    int64          `json:"arret"` // des machines, s
	NbArrets int            `json:"nb_arrets"`
	Sous     int            `json:"sous"`
	Arrets   []dispoRapport `json:"arrets,omitempty"`

	Alertes   int             `json:"alertes"`
	Critiques int             `json:"critiques"`
	Regles    []compteRapport `json:"regles,omitempty"`
	Longues   []alerteRapport `json:"longues,omitempty"`

	NbTaches int             `json:"nb_taches"`
	Taches   []compteRapport `json:"taches,omitempty"` // tâches et sauvegardes en échec ou en retard

	NbDisques  int             `json:"nb_disques"`
	Disques    []disqueRapport `json:"disques,omitempty"` // à remplacer
	Pleins     []pleinRapport  `json:"pleins,omitempty"`
	Securite   []string        `json:"securite,omitempty"`
	Redemarrer []string        `json:"redemarrer,omitempty"`
	Internet   []lienRapport   `json:"internet,omitempty"`
	Echeances  []finRapport    `json:"echeances,omitempty"`
}

func (c *Console) lireRapportParc(ctx context.Context, mois string) (r rapportParc, trouve bool, err error) {
	err = c.parcourirLignes(ctx, `SELECT document FROM parc_rapports WHERE mois = ?`, []any{mois}, func(lire func(...any) error) error {
		var brut string
		if err := lire(&brut); err != nil {
			return err
		}
		trouve = true
		return json.Unmarshal([]byte(brut), &r)
	})
	return r, trouve, err
}

// tourRapportParc : écrit le rapport du mois fini, une fois, une heure après
// la fin du mois (les agents ont rendu ce qu'ils gardaient). Une lecture
// ratée : nouvel essai une heure plus tard.
func (c *Console) tourRapportParc(ctx context.Context, t time.Time) {
	encours := t.In(fuseau.Load()).Format("2006-01")
	debut, _, _ := bornesMois(encours)
	if c.rapportParcMois == encours || c.lecteur == nil || t.Sub(debut) < time.Hour || t.Before(c.rapportParcEssai) {
		return
	}
	c.rapportParcEssai = t.Add(time.Hour)
	mois := debut.AddDate(0, 0, -1).Format("2006-01")
	_, trouve, err := c.lireRapportParc(ctx, mois)
	if err == nil && !trouve && t.Sub(debut) < delaiFigerParc {
		err = c.figerRapportParc(ctx, mois, t)
	}
	if err != nil {
		if ctx.Err() == nil {
			c.journal.Error("rapport du mois du parc", "erreur", err)
		}
		return
	}
	c.rapportParcMois = encours
}

// errRapportParcLecture : rien n'est écrit, nouvel essai une heure plus tard.
var errRapportParcLecture = errors.New("une lecture a échoué")

func (c *Console) figerRapportParc(ctx context.Context, mois string, t time.Time) error {
	suivi, lectures := suivreLectures(ctx)
	r := c.calculerRapportParc(suivi, mois, t)
	if lectures.ratee.Load() {
		return errRapportParcLecture
	}
	if r.Machines+r.NbArrets+r.Alertes == 0 { // mirador ne suivait rien ce mois-là
		return nil
	}
	r.Fini = true
	brut, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if _, err = c.db.ExecContext(ctx, `INSERT OR REPLACE INTO parc_rapports(mois, ecrit_le, document) VALUES (?, ?, ?)`, mois, t.Unix(), string(brut)); err != nil {
		return err
	}
	debut, _, _ := bornesMois(mois)
	_, err = c.db.ExecContext(ctx, `DELETE FROM parc_rapports WHERE mois < ?`, debut.AddDate(0, 1-gardeRapports, 0).Format("2006-01"))
	return err
}

// calculerRapportParc : le mois, jusqu'à t s'il n'est pas fini.
func (c *Console) calculerRapportParc(ctx context.Context, mois string, t time.Time) rapportParc {
	r := rapportParc{Mois: mois}
	debut, fin, ok := bornesMois(mois)
	if !ok {
		return r
	}
	if fin.After(t) {
		fin = t
	}
	c.dispoRapport(ctx, &r, debut, fin)
	c.alertesRapport(ctx, &r, debut, fin)
	c.etatRapport(ctx, &r, fin, t)
	// Heures données par leur fin : la première finit une heure après minuit.
	var liens []lienInternet
	if h1, h2 := debut.Add(time.Hour), fin.Truncate(time.Hour); h2.After(h1) { // deux premières heures du mois : rien à lire
		liens, _ = c.liensInternet(ctx, i18n.FR, h1, h2)
	}
	for _, l := range liens {
		if l.Heures > 0 {
			r.Internet = append(r.Internet, lienRapport{cmp.Or(l.Site, l.Instance), l.Etat, l.Perte, int64(l.Coupe.Seconds()), l.Heures})
		}
	}
	return r
}

// dispoRapport : même calcul que la page Disponibilité.
func (c *Console) dispoRapport(ctx context.Context, r *rapportParc, debut, fin time.Time) {
	reg, err := notif.LireReglages(ctx, c.db)
	c.lectureRatee(ctx, "rapport du mois : réglages", err)
	pannes, maint := c.pannes(ctx, reg.ReglesPanne, debut, fin), c.maintenancesMachines(ctx, debut, fin)
	objectifs := c.lireObjectifs(ctx)
	somme := 0.0
	ajouter := func(cle, nom string, sonde bool, suivi time.Time) bool {
		d := debut
		if suivi.After(d) {
			d = suivi
		}
		total := fin.Unix() - d.Unix()
		if total <= 0 {
			return false
		}
		iv := reunir(retirer(pannes[cle], maint[cle]))
		x := dispoRapport{Nom: nom, Sonde: sonde, Arret: dureeDans(iv, d.Unix(), fin.Unix())}
		for _, i := range iv {
			x.Coupes += b2i(i.f > d.Unix() && i.d < fin.Unix())
		}
		x.Atteint = 100 * (1 - float64(x.Arret)/float64(total))
		obj := ObjectifDefaut
		if v := objectifs[cle]; v > 0 && v <= 100 {
			obj = v
		}
		x.Sous = x.Atteint < obj
		if !sonde {
			somme += x.Atteint
			r.Arret += x.Arret
		}
		if x.Arret > 0 {
			r.Arrets = append(r.Arrets, x)
			r.Sous += b2i(x.Sous)
		}
		return true
	}
	ms, err := c.machines(ctx)
	c.lectureRatee(ctx, "rapport du mois : machines", err)
	for _, m := range ms {
		if m.Statut == "approuvee" && ajouter("m:"+m.Nom, m.Nom, false, time.Unix(m.CreeLe, 0)) {
			r.Machines++
		}
	}
	ss, err := flotte.LireSondes(ctx, c.db)
	c.lectureRatee(ctx, "rapport du mois : sondes", err)
	for _, s := range ss {
		if !s.Pause && ajouter("s:"+s.Nom, s.Nom, true, time.Time{}) {
			r.Sondes++
		}
	}
	if r.Machines > 0 {
		r.Dispo = somme / float64(r.Machines)
	}
	r.NbArrets = len(r.Arrets)
	slices.SortStableFunc(r.Arrets, func(a, b dispoRapport) int { return cmp.Compare(a.Atteint, b.Atteint) })
	r.Arrets = r.Arrets[:min(len(r.Arrets), maxLignesParc)]
}

func (c *Console) alertesRapport(ctx context.Context, r *rapportParc, debut, fin time.Time) {
	as := c.alertesSemaine(ctx, debut, fin)
	regles, taches := map[string]int{}, map[string]int{}
	for _, a := range as {
		grave := a.gravite == "critical"
		if a.gravite == "info" {
			continue
		}
		r.Alertes++
		r.Critiques += b2i(grave)
		regles[a.regle]++
		r.Longues = append(r.Longues, alerteRapport{a.regle, a.machine, int64(a.duree.Seconds()), grave})
		if reglesTaches[a.regle] {
			taches[cmp.Or(strings.Trim(a.machine+" · "+a.objet, " ·"), libelleRegle(a.regle))]++
		}
	}
	classer := func(m map[string]int, n int) []compteRapport {
		var l []compteRapport
		for k, v := range m {
			l = append(l, compteRapport{k, v})
		}
		slices.SortFunc(l, func(a, b compteRapport) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Nom, b.Nom)) })
		return l[:min(len(l), n)]
	}
	r.Regles, r.Taches, r.NbTaches = classer(regles, 8), classer(taches, maxLignesParc), len(taches)
	slices.SortStableFunc(r.Longues, func(a, b alerteRapport) int { return cmp.Compare(b.Duree, a.Duree) })
	r.Longues = r.Longues[:min(len(r.Longues), 8)]
}

// etatRapport : l'état à la fin du mois (ou maintenant).
func (c *Console) etatRapport(ctx context.Context, r *rapportParc, fin, t time.Time) {
	for _, d := range c.lireDisques(ctx, fin) {
		r.NbDisques++
		if d.Ennui() && len(r.Disques) < maxLignesParc {
			r.Disques = append(r.Disques, disqueRapport{d.Machine, d.Nom, d.Etat, d.Raisons})
		}
	}
	// Prévisions gardées 10 min en mémoire, sans leur date : toujours celles
	// de maintenant.
	pleins := fusionPrevisions(c.previsionsDisques(ctx, `instance=~".+", `+fsIgnores, t), c.previsionsRAID(ctx, t))
	for _, k := range slices.Sorted(maps.Keys(pleins)) {
		if j := pleins[k]; j < joursPrevision && !math.IsNaN(j) && len(r.Pleins) < maxLignesParc {
			m, montage, _ := strings.Cut(k, "|")
			r.Pleins = append(r.Pleins, pleinRapport{m, montage, int(j)})
		}
	}
	slices.SortStableFunc(r.Pleins, func(a, b pleinRapport) int { return cmp.Compare(a.Jours, b.Jours) })
	machines := func(expr string) (l []string) {
		es, err := c.instantParc(ctx, expr, fin)
		c.lectureRatee(ctx, "rapport du mois : mises à jour", err)
		for _, e := range es {
			if m := e.Etiquettes.Get("instance"); e.Valeur > 0 && m != "" && !slices.Contains(l, m) {
				l = append(l, m)
			}
		}
		slices.SortFunc(l, comparerNaturel)
		return l
	}
	r.Securite, r.Redemarrer = machines(exprPaquetsSecurite), machines(exprRedemarrage)
	// Sans les départs : cette page est lue par tous les comptes.
	for _, e := range c.toutesEcheances(ctx, i18n.FR, false, fin) {
		if e.Jours >= 0 && e.Jours <= joursEcheanceProche && len(r.Echeances) < maxLignesParc {
			r.Echeances = append(r.Echeances, finRapport{e.Genre, e.Machine, e.Nom, e.ISO()})
		}
	}
}

// --- Page ------------------------------------------------------------------------

type ligneDisqueRapport struct {
	disqueRapport
	Libelle string
	Textes  []string
}

type ligneFinRapport struct {
	echeance
	Date string
}

type vueRapportParc struct {
	rapportParc
	Titre     string
	EnCours   bool
	Rien      bool
	Choix     []choixPersonne
	Avant     string // « novembre 2026 » ; vide : rien à comparer
	AvantR    rapportParc
	DispoT    string
	AvantD    string
	Disks     []ligneDisqueRapport
	Fins      []ligneFinRapport
	Incomplet bool

	lg i18n.Langue
}

// Pour la page, dans sa langue.
func (v vueRapportParc) Pct(p float64) string   { return i18n.Valeur(v.lg, pct(p)) + " %" }
func (v vueRapportParc) Perte(p float64) string { return pourcentPerte(v.lg, p) }
func (v vueRapportParc) Arrete(s int64) string  { return dureeArretL(v.lg, s) }
func (v vueRapportParc) TexteEtat(e string) string {
	return map[string]string{"ok": "bonne", "attention": "moyenne", "erreur": "mauvaise"}[e]
}

func (c *Console) pageRapportParc(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	encours := q.t.In(fuseau.Load()).Format("2006-01")
	mois := q.r.URL.Query().Get("mois")
	if _, _, ok := bornesMois(mois); !ok || len(mois) != 7 {
		mois = encours
	}
	v := vueRapportParc{Titre: nomMois(q.l, mois), EnCours: mois == encours, lg: q.l}
	liste := []string{encours}
	err := c.parcourirLignes(ctx, `SELECT mois FROM parc_rapports WHERE mois != ? ORDER BY mois DESC`, []any{encours}, func(lire func(...any) error) error {
		var m string
		err := lire(&m)
		liste = append(liste, m)
		return err
	})
	c.lectureRatee(ctx, "rapport du mois : liste", err)
	for _, m := range liste {
		v.Choix = append(v.Choix, choixPersonne{Valeur: m, Nom: nomMois(q.l, m), Coche: m == mois})
	}
	if v.EnCours {
		v.rapportParc = c.calculerRapportParc(ctx, mois, q.t)
	} else {
		r, trouve, err := c.lireRapportParc(ctx, mois)
		c.lectureRatee(ctx, "rapport du mois", err)
		v.rapportParc, v.Rien = r, !trouve
	}
	debut, _, _ := bornesMois(mois)
	avant := debut.AddDate(0, 0, -1).Format("2006-01")
	if r, trouve, err := c.lireRapportParc(ctx, avant); trouve && err == nil {
		v.Avant, v.AvantR = nomMois(q.l, avant), r
	}
	for _, d := range v.Disques {
		x := ligneDisqueRapport{disqueRapport: d, Libelle: disqueParc{Etat: d.Etat}.LibelleEtat()}
		for _, y := range d.Raisons {
			x.Textes = append(x.Textes, y.texte(q.l))
		}
		v.Disks = append(v.Disks, x)
	}
	for _, e := range v.Echeances {
		if le, err := time.Parse(time.DateOnly, e.Le); err == nil {
			x := echeance{dateFin: dateFin{Le: le}, Genre: e.Genre, Machine: e.Machine, Nom: e.Nom}
			v.Fins = append(v.Fins, ligneFinRapport{x, x.Jour(q.l)})
		}
	}
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "rapport-parc", "Rapport du mois", "alertes", v)
}
