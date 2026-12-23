// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Adresse d'une sonde (SPEC § 304) : textes sans secret, étiquettes
// entières. L'alerte reste donc la même, et se ferme dès que l'adresse
// change, même si seule la partie cachée change.
func TestTextesSansSecretAlerteReconnue(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	const cible = "https://u:SECRET@h.example/etat?token=SECRET"
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "SondeEnEchec", Expr: `max by (instance, sonde, type, cible) (mirador_sonde_succes) == 0`,
		Resume: resumeSondeEnEchec, Description: "Voir {{ $labels.cible }}.",
		Pour: Duree(time.Minute), Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_sonde_succes", "instance", "lan", "sonde", "Site", "type", "http", "cible", cible),
		t0, t0.Add(3*time.Minute), 30*time.Second, func(time.Time) float64 { return 0 })
	connue := SondeConnue{Instance: "lan", Type: "http", Cible: cible}
	rec := &recepteurTest{}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec, Sondes: func(context.Context) (map[string]SondeConnue, error) {
		return map[string]SondeConnue{"Site": connue}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	m.EvaluerTout(ctx, t0.Add(time.Minute))
	m.EvaluerTout(ctx, t0.Add(3*time.Minute))
	evs := rec.vider()
	if len(evs) != 1 {
		t.Fatalf("un début attendu : %v", evs)
	}
	a := evs[0].Alerte
	if a.Resume != "Sonde Site en échec (https://h.example/etat…)" || a.Description != "Voir https://h.example/etat…." {
		t.Errorf("textes : %q, %q", a.Resume, a.Description)
	}
	if a.Etiquettes.Get("cible") != cible {
		t.Errorf("étiquette changée : %q", a.Etiquettes.Get("cible"))
	}
	if b, _ := LireAlerte(ctx, db, a.ID); strings.Contains(b.Resume+b.Description, "SECRET") {
		t.Errorf("secret gardé en base : %q", b.Resume)
	}
	// Seul le jeton change : l'ancienne alerte se ferme.
	connue.Cible = "https://u:SECRET@h.example/etat?token=AUTRE"
	m.SondesChangees(ctx)
	if evs := rec.vider(); len(evs) != 1 || evs[0].Type != "fin" || strings.Contains(evs[0].Alerte.Resume, "SECRET") {
		t.Errorf("fin attendue : %v", evs)
	}
}

func TestEtiquettesMontrees(t *testing.T) {
	sans := labels.FromStrings("cible", "https://h/x", "nom", "h/x")
	if got := EtiquettesMontrees(sans); !labels.Equal(got, sans) {
		t.Errorf("rien à cacher : %s", got)
	}
	got := EtiquettesMontrees(labels.FromStrings("cible", "https://h/x?k=SECRET", "nom", "h/x_k_SECRET", "instance", "web"))
	if want := labels.FromStrings("cible", "https://h/x…", "nom", "h/x…", "instance", "web"); !labels.Equal(got, want) {
		t.Errorf("%s, attendu %s", got, want)
	}
}
