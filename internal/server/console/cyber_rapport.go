// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/changements"
)

// Page « Cybersécurité », onglet « Rapport du mois » (SPEC § 405) : ce qui a
// été réglé, ce qui traîne, et les chiffres du mois, à imprimer.
//
// Les données d'origine ne durent que quelques semaines (les connexions SSH
// ratées, sept jours). Les totaux de chaque jour sont donc recopiés toutes les
// heures dans le rapport du mois en cours ; au début du mois suivant, il est
// écrit une dernière fois et ne change plus.

const (
	vieuxPoint       = 30 * unJour
	maxLignesRapport = 100
	gardeRapports    = 24 // mois
	rythmeRapport    = time.Hour
	delaiFiger       = 40 * unJour // au-delà, les points réglés sont déjà effacés
)

type ligneMois struct {
	Machine  string `json:"machine,omitempty"`
	Gravite  string `json:"gravite"`
	Titre    string `json:"titre"`
	Objet    string `json:"objet,omitempty"`
	Texte    string `json:"texte,omitempty"`
	Premiere int64  `json:"premiere"`
	AuMoins  bool   `json:"au_moins,omitempty"`
	RegleLe  int64  `json:"regle_le,omitempty"`
}

type departRapport struct {
	Nom   string `json:"nom"`
	Le    int64  `json:"le"`
	Reste int    `json:"reste"`
}

// jourRapport : connexions SSH ratées, paquets bloqués et mots de passe de
// messagerie refusés.
type jourRapport struct {
	SSH  int64 `json:"ssh"`
	Flux int64 `json:"flux"`
	Mail int64 `json:"mail,omitempty"`
	// Adresses qui ont passé le pare-feu (cyber_rapport_attaques.go).
	Adresses int            `json:"adresses,omitempty"`
	Pays     map[string]int `json:"pays,omitempty"`
	Reseaux  map[string]int `json:"reseaux,omitempty"`
	Vu       bool           `json:"vu,omitempty"` // noté, même à zéro
}

type rapportMois struct {
	Mois  string                 `json:"mois"` // AAAA-MM
	Fini  bool                   `json:"fini,omitempty"`
	Jours map[string]jourRapport `json:"jours,omitempty"` // AAAA-MM-JJ, UTC

	Regles     []ligneMois `json:"regles,omitempty"`
	NbRegles   int         `json:"nb_regles"`
	ReglesGrav int         `json:"regles_graves"`
	Delai      int64       `json:"delai"` // délai du milieu, en secondes ; 0 : inconnu
	Apparus    int         `json:"apparus"`
	Ouverts    int         `json:"ouverts"`
	Graves     int         `json:"graves"`
	Acceptes   int         `json:"acceptes"`
	Vieux      []ligneMois `json:"vieux,omitempty"`
	NbVieux    int         `json:"nb_vieux"`

	Alertes     int             `json:"alertes"`
	Critiques   int             `json:"critiques"`
	Changements int             `json:"changements"`
	Departs     []departRapport `json:"departs,omitempty"`
	// Depuis : premier relevé des points, s'il est dans le mois.
	Depuis int64 `json:"depuis,omitempty"`
}

// bornesMois : début du mois et du suivant, dans le fuseau de l'interface.
func bornesMois(mois string) (debut, fin time.Time, ok bool) {
	debut, err := time.ParseInLocation("2006-01", mois, fuseau.Load())
	return debut, debut.AddDate(0, 1, 0), err == nil
}

func (c *Console) lireRapport(ctx context.Context, mois string) (r rapportMois, ecrit time.Time, err error) {
	err = c.parcourirLignes(ctx, `SELECT document, ecrit_le FROM cyber_rapports WHERE mois = ?`, []any{mois}, func(lire func(...any) error) error {
		var brut string
		var le int64
		if err := lire(&brut, &le); err != nil {
			return err
		}
		ecrit = time.Unix(le, 0)
		return json.Unmarshal([]byte(brut), &r)
	})
	r.Mois = mois
	return r, ecrit, err
}

func (c *Console) ecrireRapport(ctx context.Context, r rapportMois, t time.Time) error {
	brut, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `INSERT OR REPLACE INTO cyber_rapports(mois, ecrit_le, document) VALUES (?, ?, ?)`, r.Mois, t.Unix(), string(brut))
	return err
}

// figerRapport : totaux du jour toutes les heures ; le mois fini une fois.
func (c *Console) figerRapport(ctx context.Context, t time.Time) error {
	l := t.In(fuseau.Load())
	encours := l.Format("2006-01")
	r, ecrit, err := c.lireRapport(ctx, encours)
	if err != nil {
		return err
	}
	debut, _, _ := bornesMois(encours)
	avant, ecritAvant, err := c.lireRapport(ctx, debut.AddDate(0, 0, -1).Format("2006-01"))
	if err != nil {
		return err
	}
	// Les jours sont comptés en UTC : à Paris, le mois finit une à deux heures
	// avant son dernier jour. Attendre la fin des deux.
	finUTC := time.Date(debut.Year(), debut.Month(), 1, 0, 0, 0, 0, time.UTC)
	if !avant.Fini && !t.Before(finUTC) && t.Sub(debut) < delaiFiger {
		var depuis int64
		if _, err := lireJSONReglage(ctx, c.db, clePointsDepuis, &depuis); err != nil {
			return err
		}
		if !ecritAvant.IsZero() || depuis > 0 && depuis < debut.Unix() { // sinon : mirador ne suivait rien
			// Une lecture ratée (mesures, personnes) : pas figé, il le serait
			// avec des zéros, pour toujours. Nouvel essai au passage suivant
			// (SPEC § 625).
			ctxMois, lectures := suivreLectures(ctx)
			if err := c.remplirRapport(ctxMois, &avant, t); err != nil {
				return err
			}
			c.attaquesRapport(ctxMois, &avant, t)
			if !lectures.ratee.Load() {
				avant.Fini = true
				if err := c.ecrireRapport(ctx, avant, t); err != nil {
					return err
				}
			}
		}
		_, err := c.db.ExecContext(ctx, `DELETE FROM cyber_rapports WHERE mois < ?`, debut.AddDate(0, -gardeRapports, 0).Format("2006-01"))
		if err != nil {
			return err
		}
	}
	if t.Sub(ecrit) < rythmeRapport && !t.Before(ecrit) {
		return nil
	}
	if err := c.joursRapport(ctx, &r, t); err != nil {
		return err
	}
	c.attaquesRapport(ctx, &r, t)
	return c.ecrireRapport(ctx, r, t)
}

// joursRapport : totaux des jours du mois encore connus.
func (c *Console) joursRapport(ctx context.Context, r *rapportMois, t time.Time) error {
	f := c.opt.Flux
	if r.Jours == nil {
		r.Jours = map[string]jourRapport{}
	}
	debut := time.Unix(debutJour(t.AddDate(0, 0, 1-joursCyber)), 0)
	noter := func(par map[string]int64, poser func(*jourRapport, int64)) {
		for j, n := range par {
			if strings.HasPrefix(j, r.Mois+"-") {
				x := r.Jours[j]
				poser(&x, n)
				r.Jours[j] = x
			}
		}
	}
	// max : le premier jour lu peut avoir perdu ses premières heures.
	if f != nil && f.SSH != nil {
		l, err := f.SSH.ParJour(ctx, debut)
		if err != nil {
			return err
		}
		noter(l, func(x *jourRapport, n int64) { x.SSH = max(x.SSH, n) })
	}
	if c.opt.Messagerie != nil {
		// Gardés plus longtemps que le reste : tout le mois, dès le premier jour.
		mois, _, _ := bornesMois(r.Mois)
		tous := map[string]int64{}
		for _, s := range c.opt.Messagerie.Liste() {
			l, err := s.EchecsParJour(ctx, mois.AddDate(0, 0, -1))
			if err != nil {
				return err
			}
			for j, n := range l {
				tous[j] += n
			}
		}
		noter(tous, func(x *jourRapport, n int64) { x.Mail = max(x.Mail, n) })
	}
	if f != nil && f.Entrants != nil {
		l, err := f.Entrants.ParJour(ctx, debut, t)
		if err != nil {
			return err
		}
		noter(l, func(x *jourRapport, n int64) { x.Flux = max(x.Flux, n) })
	}
	return nil
}

// remplirRapport : tout, sauf les jours déjà notés qui ne se lisent plus.
func (c *Console) remplirRapport(ctx context.Context, r *rapportMois, t time.Time) error {
	debut, fin, ok := bornesMois(r.Mois)
	if !ok {
		return fmt.Errorf("mois illisible : %q", r.Mois)
	}
	if err := c.joursRapport(ctx, r, t); err != nil {
		return err
	}
	bout := min(t.Unix(), fin.Unix())
	*r = rapportMois{Mois: r.Mois, Jours: r.Jours}
	var depuis int64
	if _, err := lireJSONReglage(ctx, c.db, clePointsDepuis, &depuis); err != nil {
		return err
	}
	if depuis > debut.Unix() {
		r.Depuis = depuis
	}
	ps, err := lirePointsSuivis(ctx, c, "WHERE gravite != 'info' AND premiere < ?", fin.Unix())
	if err != nil {
		return err
	}
	var delais []int64
	for _, p := range ps {
		x := ligneMois{p.Machine, p.Gravite, p.Titre, p.Objet, p.Texte, p.Premiere, p.AuMoins, p.RegleLe}
		if p.Premiere >= debut.Unix() && !p.AuMoins {
			r.Apparus++
		}
		switch {
		case p.RegleLe > 0 && p.RegleLe < debut.Unix(): // un mois d'avant
		case p.RegleLe > 0 && p.RegleLe < fin.Unix():
			r.Regles = append(r.Regles, x)
			if p.Gravite == "erreur" {
				r.ReglesGrav++
			}
			if !p.AuMoins {
				delais = append(delais, p.RegleLe-p.Premiere)
			}
		case p.Accepte:
			r.Acceptes++
		default:
			x.RegleLe = 0
			r.Ouverts++
			if p.Gravite == "erreur" {
				r.Graves++
			}
			if bout-p.Premiere >= int64(vieuxPoint.Seconds()) {
				r.Vieux = append(r.Vieux, x)
			}
		}
	}
	if slices.Sort(delais); len(delais) > 0 {
		r.Delai = delais[len(delais)/2]
	}
	slices.SortFunc(r.Regles, func(a, b ligneMois) int { return int(b.RegleLe - a.RegleLe) })
	slices.SortFunc(r.Vieux, func(a, b ligneMois) int { return int(a.Premiere - b.Premiere) })
	r.NbRegles, r.NbVieux = len(r.Regles), len(r.Vieux)
	r.Regles, r.Vieux = r.Regles[:min(len(r.Regles), maxLignesRapport)], r.Vieux[:min(len(r.Vieux), maxLignesRapport)]

	regles, err := alertes.ListerRegles(ctx, c.db)
	if err != nil {
		return err
	}
	secu := map[string]bool{}
	for _, x := range regles {
		secu[x.Nom] = x.Groupe == "securite" || strings.HasPrefix(x.Nom, "ParefeuInput")
	}
	err = c.parcourirLignes(ctx, `SELECT regle, gravite, count(*) FROM alertes WHERE active_le >= ? AND active_le < ? GROUP BY 1, 2`,
		[]any{debut.UnixMilli(), fin.UnixMilli()}, func(lire func(...any) error) error {
			var regle, gravite string
			var n int
			err := lire(&regle, &gravite, &n)
			if secu[regle] {
				r.Alertes += n
				if gravite == alertes.Critique {
					r.Critiques += n
				}
			}
			return err
		})
	if err != nil {
		return err
	}
	types, err := json.Marshal(changements.Cyber)
	if err != nil {
		return err
	}
	err = c.parcourirLignes(ctx, `SELECT count(*) FROM changements WHERE le >= ? AND le < ? AND type IN (SELECT value FROM json_each(?))`,
		[]any{debut.Unix(), fin.Unix(), string(types)}, func(lire func(...any) error) error { return lire(&r.Changements) })
	if err != nil {
		return err
	}
	var acces *accesParc
	for _, p := range c.lirePersonnes(ctx) {
		if p.Depart < debut.Unix() || p.Depart >= fin.Unix() {
			continue
		}
		if acces == nil {
			a := c.lireAcces(ctx, t)
			acces = &a
		}
		r.Departs = append(r.Departs, departRapport{p.Nom, p.Depart, acces.de(p).Ouverts})
	}
	return nil
}

// --- Page ------------------------------------------------------------------------

// avantRapport : le mois d'avant, à côté de chaque chiffre (SPEC § 487). Un
// zéro n'est pas montré : rien vu, ou pas encore suivi.
type avantRapport struct {
	Nom                                   string // vide : rien à comparer
	Regles, Apparus, Alertes, Changements int    // mois fini seulement
	Ouverts                               int
	Milieu                                string
	SSH, Flux, Mail                       int // mois en cours : les mêmes jours
	origines                              origines
}

// moisAvant : seulement un mois fini et suivi en entier.
func (c *Console) moisAvant(ctx context.Context, l i18n.Langue, mois string, encours bool, t time.Time) (a avantRapport) {
	debut, _, _ := bornesMois(mois)
	m := debut.AddDate(0, -1, 0).Format("2006-01")
	r, ecrit, err := c.lireRapport(ctx, m)
	c.lectureRatee(ctx, "cybersécurité : rapport du mois d'avant", err)
	if err != nil || ecrit.IsZero() || !r.Fini || r.Depuis > 0 {
		return a
	}
	a.Nom, a.Ouverts = nomMois(l, m), r.Ouverts
	dernier := "31"
	if encours {
		// Jours en UTC : à Paris, le mois commence avant son premier jour.
		switch u := t.UTC().Format("2006-01"); {
		case u < mois:
			dernier = "00"
		case u == mois:
			dernier = t.UTC().Format("02")
		}
	} else {
		a.Regles, a.Apparus, a.Alertes, a.Changements = r.NbRegles, r.Apparus, r.Alertes, r.Changements
		if r.Delai > 0 {
			a.Milieu = i18n.Valeur(l, dureeLisible(time.Duration(r.Delai)*time.Second))
		}
	}
	for j, x := range r.Jours {
		if j <= m+"-"+dernier {
			a.SSH, a.Flux, a.Mail = a.SSH+int(x.SSH), a.Flux+int(x.Flux), a.Mail+int(x.Mail)
		}
	}
	a.origines = originesDe(r.Jours, m+"-"+dernier)
	return a
}

type vueRapport struct {
	rapportMois
	Titre       string // « décembre 2026 »
	EnCours     bool
	Rien        bool // aucun rapport pour ce mois
	Choix       []choixPersonne
	SSH, Flux   int
	Mail        int
	Messagerie  bool // un serveur de messagerie est suivi
	Avant       avantRapport
	Origines    vueOrigines
	Du, Au      time.Time
	ResteRegles int
	ResteVieux  int
	Milieu      string // « 3 j »
}

func (c *Console) vueRapport(ctx context.Context, l i18n.Langue, mois string, t time.Time) (v vueRapport) {
	encours := t.In(fuseau.Load()).Format("2006-01")
	if _, _, ok := bornesMois(mois); !ok || len(mois) != 7 {
		mois = encours
	}
	liste := []string{encours}
	err := c.parcourirLignes(ctx, `SELECT mois FROM cyber_rapports WHERE mois != ? ORDER BY mois DESC`, []any{encours}, func(lire func(...any) error) error {
		var m string
		err := lire(&m)
		liste = append(liste, m)
		return err
	})
	c.lectureRatee(ctx, "cybersécurité : rapports", err)
	for _, m := range liste {
		v.Choix = append(v.Choix, choixPersonne{Valeur: m, Nom: nomMois(l, m), Coche: m == mois})
	}
	r, ecrit, err := c.lireRapport(ctx, mois)
	c.lectureRatee(ctx, "cybersécurité : rapport", err)
	if v.EnCours = mois == encours; !r.Fini && (v.EnCours || !ecrit.IsZero()) {
		c.lectureRatee(ctx, "cybersécurité : rapport", c.remplirRapport(ctx, &r, t))
	} else if ecrit.IsZero() {
		v.Rien = true
	}
	v.rapportMois, v.Titre = r, nomMois(l, mois)
	v.Du, v.Au, _ = bornesMois(mois)
	if v.Au = v.Au.Add(-time.Second); v.EnCours {
		v.Au = t
	}
	for _, j := range r.Jours {
		v.SSH, v.Flux, v.Mail = v.SSH+int(j.SSH), v.Flux+int(j.Flux), v.Mail+int(j.Mail)
	}
	v.Messagerie = v.Mail > 0 || c.opt.Messagerie != nil && len(c.opt.Messagerie.Liste()) > 0
	if !v.Rien {
		v.Avant = c.moisAvant(ctx, l, mois, v.EnCours, t)
	}
	v.Origines = vueDesOrigines(l, originesDe(r.Jours, mois+"-31"), v.Avant.origines)
	v.ResteRegles, v.ResteVieux = r.NbRegles-len(r.Regles), r.NbVieux-len(r.Vieux)
	if r.Delai > 0 {
		v.Milieu = i18n.Valeur(l, dureeLisible(time.Duration(r.Delai)*time.Second))
	}
	return v
}

// nomMois : « décembre 2026 ».
func nomMois(l i18n.Langue, mois string) string {
	d, _, ok := bornesMois(mois)
	if !ok {
		return mois
	}
	return i18n.Valeur(l, moisAnnee(d))
}

// AgeJours : « depuis 45 j » à la fin du mois montré.
func (v vueRapport) AgeJours(x ligneMois) int {
	return int(v.Au.Sub(time.Unix(x.Premiere, 0)) / unJour)
}
