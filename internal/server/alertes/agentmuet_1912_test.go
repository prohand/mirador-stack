// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Revue du 19/12, SPEC § 245 : AgentMuet attend deux relevés de la machine
// (60 s au moins). Avant, un agent réglé à 1 min faisait clignoter
// l'alerte (lag jusqu'à 60 s + délai d'envoi).
//   - « lent » : 1 min, se tait à « derniere » ;
//   - « rapide » : 30 s, se tait à « derniere » ;
//   - « ancien » : agent sans rythme annoncé, 30 s, se tait à « derniere » ;
//   - « vivant » : 1 min, répond jusqu'au bout.
func TestAgentMuetSelonRythme(t *testing.T) {
	ctx := context.Background()
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-3 * time.Hour)
	fin := t0.Add(2*time.Hour + 30*time.Minute)
	derniere := t0.Add(time.Hour)
	uname := func(m string) labels.Labels { return labels.FromStrings("__name__", "node_uname_info", "instance", m) }
	rythme := func(m string) labels.Labels {
		return labels.FromStrings("__name__", MetriqueIntervalleAgent, "instance", m)
	}
	app := donnees.Appender(ctx)
	for ts := t0; !ts.After(fin); ts = ts.Add(30 * time.Second) {
		ms := ts.UnixMilli()
		minute := ts.Second() == 0
		if !ts.After(derniere) {
			if minute {
				_, _ = app.Append(0, uname("lent"), ms, 1)
				_, _ = app.Append(0, rythme("lent"), ms, 60)
			}
			_, _ = app.Append(0, uname("rapide"), ms, 1)
			_, _ = app.Append(0, rythme("rapide"), ms, 30)
			_, _ = app.Append(0, uname("ancien"), ms, 1)
		}
		if minute {
			_, _ = app.Append(0, uname("vivant"), ms, 1)
			_, _ = app.Append(0, rythme("vivant"), ms, 60)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: baseTest(t), Donnees: donnees})
	if err != nil {
		t.Fatal(err)
	}
	muettes := func(ts time.Time) string {
		res, err := m.requete(ctx, ExprAgentMuet, ts)
		if err != nil {
			t.Fatal(err)
		}
		var noms []string
		for _, x := range res {
			noms = append(noms, x.etq.Get("instance"))
		}
		sort.Strings(noms)
		return strings.Join(noms, ",")
	}
	for _, c := range []struct {
		apres time.Duration
		veut  string
	}{
		{0, ""},
		{59 * time.Second, ""},
		// Le délai d'envoi d'un agent à 1 min : pas encore muet.
		{65 * time.Second, "ancien,rapide"},
		{119 * time.Second, "ancien,rapide"},
		{125 * time.Second, "ancien,lent,rapide"},
		// Fin des deux premières parties (15 min) : la 3e prend le relais.
		{14*time.Minute + 30*time.Second, "ancien,lent,rapide"},
		{15 * time.Minute, "ancien,lent,rapide"},
		{15*time.Minute + 1*time.Second, "ancien,lent,rapide"},
		{time.Hour, "ancien,lent,rapide"},
	} {
		if got := muettes(derniere.Add(c.apres)); got != c.veut {
			t.Errorf("%v après : %q, attendu %q", c.apres, got, c.veut)
		}
	}
	// « vivant » à 1 min, regardé juste avant chacun de ses relevés : jamais muet.
	for ts := t0.Add(10 * time.Minute); ts.Before(fin); ts = ts.Add(7*time.Minute + 13*time.Second) {
		if got := muettes(ts); strings.Contains(got, "vivant") {
			t.Fatalf("vivant muet à %v", ts.Sub(t0))
		}
	}
}

// La règle posée par défaut avant le 19/12 (SPEC § 45) est remplacée, sa
// description aussi ; celle que l'utilisateur a changée est gardée.
func TestCorrectionAgentMuet1912(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	maintenant := time.Now()
	r := Regle{Nom: "AgentMuet", Groupe: "hote", Intervalle: Duree(30 * time.Second), Expr: exprAgentMuet45,
		Gravite: Critique, Active: true, Resume: resumeAgentMuet, Description: descrAgentMuet45}
	perso := r
	perso.Nom, perso.Description = "AgentMuetPerso", "à moi"
	perso.Expr = strings.Replace(exprAgentMuet45, "> 60", "> 300", 1)
	if _, err := Enregistrer(ctx, db, []Regle{r, perso}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, maintenant); err != nil || n != 1 {
		t.Fatalf("%d, %v", n, err)
	}
	regles, err := ListerRegles(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range regles {
		switch x.Nom {
		case "AgentMuet":
			if x.Expr != ExprAgentMuet || x.Description != descrAgentMuet || !strings.Contains(x.Note, "§ 245") {
				t.Errorf("AgentMuet : %q / %q / %q", x.Expr, x.Description, x.Note)
			}
			if _, err := x.Valider(); err != nil {
				t.Error(err)
			}
		case "AgentMuetPerso":
			if x.Expr != perso.Expr || x.Description != "à moi" {
				t.Errorf("règle de l'utilisateur modifiée : %q", x.Expr)
			}
		}
	}
}
