// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"
	"testing"
	"time"
)

// SPEC § 551 : une base d'avant reçoit la majuscule une seule fois ; un texte
// de l'utilisateur et une règle coupée restent comme ils sont.
func TestMajusculeReglesEnBase(t *testing.T) {
	ctx, db, t0 := context.Background(), baseTest(t), time.Now()
	var fournie Regle
	for _, r := range ReglesMirador() {
		if r.Nom == "SauvegardeIllisible" {
			fournie = r
		}
	}
	if !strings.Contains(fournie.Resume, "Mirador") || !strings.Contains(fournie.Description, "Mirador") {
		t.Fatalf("règle fournie sans majuscule : %+v", fournie)
	}
	ancienne := fournie
	ancienne.Resume = strings.ReplaceAll(fournie.Resume, "Mirador", "mirador")
	ancienne.Description = strings.ReplaceAll(fournie.Description, "Mirador", "mirador")
	ancienne.Note = "expression corrigée par mirador (SPEC § 391) : limite adaptée"
	ancienne.Active = false
	perso := fournie
	perso.Nom, perso.Resume, perso.Description, perso.Note = "Perso", "mon mirador à moi", "vu dans mirador", "note de mirador"
	if _, err := Enregistrer(ctx, db, []Regle{ancienne, perso}, "test", t0); err != nil {
		t.Fatal(err)
	}
	for _, attendu := range []int{1, 0} {
		if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != attendu {
			t.Fatalf("corrigées : %d, attendu %d, %v", n, attendu, err)
		}
	}
	l, err := ListerRegles(ctx, db)
	if err != nil || len(l) != 2 {
		t.Fatalf("%d règles, %v", len(l), err)
	}
	for _, r := range l {
		switch r.Nom {
		case "Perso":
			if r.Resume != perso.Resume || r.Description != perso.Description || r.Note != perso.Note {
				t.Errorf("texte de l'utilisateur changé : %+v", r)
			}
		default:
			if r.Resume != fournie.Resume || r.Description != fournie.Description || r.Active ||
				r.Note != "expression corrigée par Mirador (SPEC § 391) : limite adaptée" {
				t.Errorf("règle d'avant : %+v", r)
			}
		}
	}
}
