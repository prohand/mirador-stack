// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Revue du 21/12 (SPEC § 274) : une machine qui envoie NaN n'empêche plus
// d'enregistrer les alertes des autres.
func TestNaNNeBloquePasLesAlertes(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "CodeNonNul", Groupe: "g", Intervalle: Duree(time.Minute), Expr: `code != 0`,
		Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	for inst, v := range map[string]float64{"malade": 3, "nan": math.NaN(), "infini": math.Inf(1)} {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "code", "instance", inst), t0, t0.Add(5*time.Minute), time.Minute,
			func(time.Time) float64 { return v })
	}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Maintenant: func() time.Time { return t0.Add(-time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	m.EvaluerTout(ctx, t0.Add(2*time.Minute))
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM alertes`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d alertes en base (%v), 2 attendues : malade et infini", n, err)
	}
	for _, a := range m.EnCours() {
		if a.Machine() == "nan" {
			t.Error("alerte ouverte sur une valeur NaN")
		}
	}
}

// « pendant 1 min » choisi par l'utilisateur sur SondeEnEchec : gardé au
// redémarrage ; règles des webhooks entrants corrigées une seule fois.
func TestCorrectionsUneSeuleFois(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	t0 := time.Now()
	webhook := regleEntrante("WebhookEntrant", Avertissement)
	webhook.Absence, webhook.Active = AbsenceGarder, true // posée par une version d'avant
	if _, err := Enregistrer(ctx, db, []Regle{webhook, {Nom: "SondeEnEchec", Groupe: "sondes", Intervalle: Duree(time.Minute),
		Expr: ExprSondeEnEchec, Pour: Duree(time.Minute), Gravite: Critique, Active: true, Resume: "x", Description: "y"}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	lire := func(nom string) Regle {
		rs, err := ListerRegles(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if r.Nom == nom {
				return r
			}
		}
		t.Fatal(nom, "absente")
		return Regle{}
	}
	if _, err := CorrigerRegles(ctx, db, t0); err != nil {
		t.Fatal(err)
	}
	if r := lire("SondeEnEchec"); r.Pour != Duree(time.Minute) {
		t.Errorf("durée choisie remise à %v", r.Pour)
	}
	r := lire("WebhookEntrant")
	if r.Absence != AbsenceFermer || !strings.Contains(r.Note, "§ 274") {
		t.Errorf("webhook non corrigé : %+v", r)
	}
	// L'utilisateur revient à « garder » : son choix reste.
	r.Absence = AbsenceGarder
	if _, err := Enregistrer(ctx, db, []Regle{r}, "test", t0); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, t0); n != 0 || err != nil {
		t.Errorf("corrigée encore : %d %v", n, err)
	}
}
