// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/flotte"
)

// Frise d'une machine (demande du 20/12, SPEC § 248.4) : les 7 derniers
// jours sur une seule ligne de temps, en tête de l'onglet « Activité » :
// alertes (barres, couleur de la gravité), pannes vues par l'agent,
// coupures d'envoi (barres) et changements (traits ; redémarrages à part).
// Tout est déjà en base (aucune table de plus) ; dessin en SVG côté serveur
// (aucun style en ligne : la politique de sécurité des pages les refuse).

// pisteFrise : une ligne de la frise (une sorte d'événement).
type pisteFrise struct {
	Titre  string
	Ancre  string // bloc détaillé de la page (#changements…), vide sinon
	Barres []barreFrise
}

// friseMachine : le bloc.
type friseMachine struct {
	Graduations []string
	Grille      []float64
	Pistes      []pisteFrise
}

// dureeFriseMachine : période dessinée.
const dureeFriseMachine = 7 * 24 * time.Hour

// friseMachineL : frise des 7 jours qui finissent à t ; nil si rien ne
// s'est passé (le bloc serait vide).
func (c *Console) friseMachineL(ctx context.Context, nom string, coupures *vueCoupures, t time.Time, l i18n.Langue) *friseMachine {
	debut := t.Add(-dureeFriseMachine)
	echelle := 1000 / float64(dureeFriseMachine)
	loc := fuseau.Load()
	// place : abscisse et largeur (0 à 1000) d'un intervalle, borné à la période.
	place := func(de, a time.Time) (x, w float64) {
		if a.IsZero() || a.After(t) {
			a = t
		}
		if de.Before(debut) {
			de = debut
		}
		x, w = float64(de.Sub(debut))*echelle, float64(a.Sub(de))*echelle
		if w < largeurMinBarre {
			w = largeurMinBarre
		}
		if x+w > 1000 {
			x = 1000 - w
		}
		return x, w
	}
	quand := func(x time.Time) string { return x.In(loc).Format("02/01 15:04") }
	f := &friseMachine{}
	for g := debut; g.Before(t); g = g.Add(24 * time.Hour) {
		f.Graduations = append(f.Graduations, joursL(l, g.In(loc).Format("Mon 02")))
		f.Grille = append(f.Grille, float64(g.Sub(debut))*echelle)
	}

	// Alertes passées en alerte qui touchent la période.
	al := pisteFrise{Titre: i18n.T(l, "Alertes"), Ancre: "dernieres-alertes"}
	if as, err := alertes.HistoriqueFiltre(ctx, c.db, alertes.Filtre{Machines: c.nomsDe(nom), Coupures: perimetreDe(ctx).coupuresVues(), Activees: true, Limite: 200}); err == nil {
		for _, a := range as {
			if a.ActiveLe.IsZero() || a.ActiveLe.After(t) || (!a.Fin.IsZero() && a.Fin.Before(debut)) {
				continue
			}
			x, w := place(a.ActiveLe, a.Fin)
			fin := a.Fin
			if fin.IsZero() {
				fin = t
			}
			al.Barres = append(al.Barres, barreFrise{ID: a.ID, X: x, L: w, Classe: "g-" + a.Gravite,
				Titre: i18n.Message(l, libelleRegle(a.Regle)) + " — " + quand(a.ActiveLe) + ", " + i18n.Valeur(l, dureeLisible(fin.Sub(a.ActiveLe)))})
		}
	}
	// Pannes vues tout de suite par l'agent (OOM, service tombé…).
	pa := pisteFrise{Titre: i18n.T(l, "Pannes vues par l'agent")}
	if ps, err := flotte.ListerPannes(ctx, c.db, nom, debut, t, 200); err == nil {
		for _, p := range ps {
			x, w := place(p.Le, p.Le)
			pa.Barres = append(pa.Barres, barreFrise{X: x, L: w, Classe: "c-panne", Titre: quand(p.Le) + " — " + textePanneL(l, p)})
		}
	}
	// Coupures d'envoi (déjà lues pour le bloc du même onglet).
	co := pisteFrise{Titre: i18n.T(l, "Coupures d'envoi"), Ancre: "coupures"}
	if coupures != nil {
		for _, x := range coupures.Lignes {
			if x.Fin.Before(debut) {
				continue
			}
			px, w := place(x.Debut, x.Fin)
			co.Barres = append(co.Barres, barreFrise{X: px, L: w, Classe: "c-coupure",
				Titre: fmt.Sprintf("%s → %s, %s — %s", quand(x.Debut), quand(x.Fin), i18n.Valeur(l, dureeLisible(x.Duree)), x.Cause)})
		}
	}
	// Changements : redémarrages en premier plan (couleur à part).
	ch := pisteFrise{Titre: i18n.T(l, "Changements"), Ancre: "changements"}
	if cs, err := changements.Entre(ctx, c.db, nom, debut, t, 300); err == nil {
		for _, x := range cs {
			px, w := place(x.Le, x.Le)
			classe := "c-changement"
			if x.Type == changements.Redemarrage {
				classe = "c-redemarrage"
			}
			detail := i18n.Message(l, x.Detail)
			if r := []rune(detail); len(r) > 120 {
				detail = strings.TrimSpace(string(r[:120])) + "…"
			}
			ch.Barres = append(ch.Barres, barreFrise{X: px, L: w, Classe: classe,
				Titre: quand(x.Le) + " — " + i18n.T(l, changements.Titre(x.Type)) + i18n.T(l, " : ") + detail})
		}
	}
	for _, p := range []pisteFrise{al, pa, co, ch} {
		if len(p.Barres) > 0 {
			f.Pistes = append(f.Pistes, p)
		}
	}
	if len(f.Pistes) == 0 {
		return nil
	}
	return f
}
