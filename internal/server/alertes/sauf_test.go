// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Machines exclues d'une règle (SPEC § 202) : liste nettoyée, refus,
// audit, et effet sur le moteur (l'alerte de la machine exclue se ferme,
// celle de l'autre reste ; plus rien quand la liste est vidée).
func TestSaufMachines(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)

	// Liste : espaces, doublons et lignes vides retirés, triée.
	l, err := NettoyerSauf([]string{" pve2 ", "", "pbs", "pve2", "192.168.1.5:9100"})
	if err != nil || strings.Join(l, ",") != "192.168.1.5:9100,pbs,pve2" {
		t.Fatalf("nettoyage : %v %v", l, err)
	}
	for _, mauvais := range [][]string{{"a b"}, {"a\nb"}, {strings.Repeat("x", 201)}} {
		if _, err := NettoyerSauf(mauvais); err == nil {
			t.Errorf("accepté : %q", mauvais)
		}
	}
	trop := make([]string, SaufMaxParRegle+1)
	for i := range trop {
		trop[i] = "m" + strings.Repeat("x", i%50) + string(rune('a'+i%26)) + time.Duration(i).String()
	}
	if _, err := NettoyerSauf(trop); err == nil {
		t.Error("liste trop longue acceptée")
	}
	if ReglerSauf(ctx, db, "../x", []string{"pbs"}, "test", t0) == nil {
		t.Error("nom de règle invalide accepté")
	}

	r := Regle{Nom: "DisquePlein", Expr: `disque > 90`, Gravite: Avertissement, Intervalle: Duree(time.Minute), Active: true}
	if _, err := Enregistrer(ctx, db, []Regle{r}, "test", t0); err != nil {
		t.Fatal(err)
	}
	for _, inst := range []string{"pbs", "pve1"} {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "disque", "instance", inst),
			t0, t0.Add(20*time.Minute), 30*time.Second, func(time.Time) float64 { return 95 })
	}
	horloge := t0.Add(5 * time.Minute)
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: &recepteurTest{}, Maintenant: func() time.Time { return horloge }})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	enCours := func() string {
		var out []string
		for _, a := range m.EnCours() {
			out = append(out, a.Etiquettes.Get("instance"))
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	m.EvaluerTout(ctx, horloge)
	if got := enCours(); got != "pbs,pve1" {
		t.Fatalf("avant exclusion : %q", got)
	}

	// pbs exclue : son alerte se ferme au tour suivant, pve1 reste.
	if err := ReglerSauf(ctx, db, "DisquePlein", []string{"pbs"}, "web:admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := m.Recharger(ctx); err != nil {
		t.Fatal(err)
	}
	horloge = horloge.Add(time.Minute)
	m.EvaluerTout(ctx, horloge)
	if got := enCours(); got != "pve1" {
		t.Errorf("pbs exclue : en cours %q, attendu pve1", got)
	}
	if s, _ := LireSauf(ctx, db); strings.Join(s["DisquePlein"], ",") != "pbs" {
		t.Errorf("liste lue : %v", s)
	}

	// Même liste : pas de nouvelle ligne d'audit. Liste vidée : pbs revient.
	if err := ReglerSauf(ctx, db, "DisquePlein", []string{"pbs "}, "web:admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := ReglerSauf(ctx, db, "DisquePlein", nil, "web:admin", t0); err != nil {
		t.Fatal(err)
	}
	if s, _ := LireSauf(ctx, db); len(s) != 0 {
		t.Errorf("liste vidée : %v", s)
	}
	if err := m.Recharger(ctx); err != nil {
		t.Fatal(err)
	}
	horloge = horloge.Add(time.Minute)
	m.EvaluerTout(ctx, horloge)
	if got := enCours(); got != "pbs,pve1" {
		t.Errorf("liste vidée : en cours %q", got)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'regle_sauf' AND objet = 'DisquePlein'`).Scan(&n)
	if n != 2 {
		t.Errorf("audit : %d lignes, 2 attendues", n)
	}
}
