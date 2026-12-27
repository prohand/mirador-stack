// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"
	"testing"
	"time"
)

// SPEC § 452 : les alertes citent les pages d'aujourd'hui, et les règles déjà
// en base sont corrigées une fois, sauf un texte écrit par l'utilisateur.
func TestCheminsDesPages(t *testing.T) {
	ctx, t0 := context.Background(), time.Unix(1_800_000_000, 0)
	avant := map[string]string{"TacheEnEchec": descrTacheEchec452, "TacheEnEchecCritique": descrTacheEchec452,
		"TacheEnRetard": descrTacheRetard452, "TacheEnRetardCritique": descrTacheRetard452, "ReglesEnErreur": descrReglesEnErreur452}
	db := baseTest(t)
	var vieilles []Regle
	for nom, texte := range avant {
		r := regleFournie(t, nom)
		if strings.Contains(r.Description, "Sondes › Tâches") || strings.Contains(r.Description, "Alertes › Règles") {
			t.Errorf("%s : ancien chemin", nom)
		}
		r.Description = texte
		if nom == "TacheEnRetard" {
			r.Description = "mon texte"
		}
		vieilles = append(vieilles, r)
	}
	if _, err := Enregistrer(ctx, db, vieilles, "test", t0); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != 4 {
		t.Fatalf("corrigées : %d, %v", n, err)
	}
	l, _ := ListerRegles(ctx, db)
	for _, r := range l {
		attendu := regleFournie(t, r.Nom).Description
		if r.Nom == "TacheEnRetard" {
			attendu = "mon texte"
		}
		if r.Description != attendu {
			t.Errorf("%s : %q", r.Nom, r.Description)
		}
	}
	if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != 0 {
		t.Errorf("second passage : %d, %v", n, err)
	}
}
