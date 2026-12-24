// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Alertes en même temps (SPEC § 308) : une machine a 500 alertes au plus par
// règle, et une alerte dit qu'il y en a trop. L'autre machine garde les siennes.
func TestPlafondOuvertes(t *testing.T) {
	ctx, db, donnees := context.Background(), baseTest(t), tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "Essai", Groupe: "g", Intervalle: Duree(time.Minute), Expr: `m > 0`,
		Gravite: Avertissement, Active: true, Resume: "{{ $labels.instance }} : essai"}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	app := donnees.Appender(ctx)
	ecrire := func(inst string, n int, m time.Duration, v float64) {
		for i := range n {
			if _, err := app.Append(0, labels.FromStrings("__name__", "m", "instance", inst, "x", fmt.Sprint(i)), t0.Add(m).UnixMilli(), v); err != nil {
				t.Fatal(err)
			}
		}
	}
	ecrire("a", maxOuvertes+100, 0, 1)
	ecrire("b", 3, 0, 1)
	ecrire("a", maxOuvertes+100, 10*time.Minute, 0)
	ecrire("b", 3, 10*time.Minute, 1)
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	rec := &recepteurTest{}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	compte := func() (a, b, trop int) {
		for _, x := range m.regles["Essai"].alertes {
			switch {
			case x.Etiquettes.Get(etqPlafond) != "":
				trop++
			case x.Etiquettes.Get("instance") == "a":
				a++
			default:
				b++
			}
		}
		return a, b, trop
	}
	for i := range 3 {
		m.EvaluerTout(ctx, t0.Add(time.Duration(i)*time.Minute+time.Second))
		if a, b, trop := compte(); a != maxOuvertes || b != 3 || trop != 1 {
			t.Fatalf("tour %d : a %d, b %d, trop %d", i, a, b, trop)
		}
	}
	if evs := rec.vider(); len(evs) != maxOuvertes+4 {
		t.Errorf("%d annonces", len(evs)) // l'alerte « trop » n'est annoncée qu'une fois
	}
	m.EvaluerTout(ctx, t0.Add(10*time.Minute+time.Second))
	if a, b, trop := compte(); a != 0 || b != 3 || trop != 0 {
		t.Errorf("après retour au calme : a %d, b %d, trop %d", a, b, trop)
	}
}

// Historique borné par règle et par machine.
func TestPlafondHistorique(t *testing.T) {
	ctx, db := context.Background(), baseTest(t)
	m, err := Nouveau(ctx, Options{DB: db, Donnees: tsdbTest(t)})
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := db.Begin()
	ajouter := func(etq string, n int) {
		for range n {
			if _, err := tx.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('R', ?, 'info', 'resolue', 1, 1, 2)`, etq); err != nil {
				t.Fatal(err)
			}
		}
	}
	ajouter(`{"instance":"a"}`, maxHistorique+50)
	ajouter(`{"instance":"b","collecteur":"c"}`, maxHistorique+50)
	ajouter(`{"instance":"b"}`, 10)
	ajouter(`{}`, maxHistorique+50)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	nombre := func(where string) (n int) {
		if err := db.QueryRow(`SELECT count(*) FROM alertes WHERE ` + where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	a := &Alerte{Regle: "R", Etiquettes: labels.FromStrings("instance", "a")}
	var lot []*Alerte
	for range pasHistorique - 1 {
		lot = append(lot, a)
	}
	_ = m.limiterHistorique(ctx, lot)
	if n := nombre(`etiquettes = '{"instance":"a"}'`); n != maxHistorique+50 {
		t.Errorf("compté trop tôt : %d", n)
	}
	if err := m.limiterHistorique(ctx, []*Alerte{a}); err != nil {
		t.Fatal(err)
	}
	if n := nombre(`etiquettes = '{"instance":"a"}'`); n != maxHistorique {
		t.Errorf("a : %d", n)
	}
	if n := nombre(`1`); n != 3*maxHistorique+110 {
		t.Errorf("autres machines touchées : %d", n)
	}
}

// Règles sans étiquette de machine et webhooks : pas de limite ici.
func TestPlafondSansMachine(t *testing.T) {
	regle := func(expr string) *etatRegle {
		e, err := AnalyserExpr(expr)
		if err != nil {
			t.Fatal(err)
		}
		return &etatRegle{expr: e}
	}
	if regle(`mirador_webhook_alerte{gravite="info"} == 1`).nouveauPlafond() != nil {
		t.Error("webhooks limités")
	}
	p := regle(`up == 0 or mirador_webhook_alerte`).nouveauPlafond()
	if p == nil {
		t.Fatal("règle mixte sans limite")
	}
	for range maxOuvertes + 10 {
		if !p.accepter(labels.FromStrings("x", "1")) {
			t.Fatal("alerte sans machine refusée")
		}
	}
}
