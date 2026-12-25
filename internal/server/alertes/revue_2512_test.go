// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// regleFournie : une règle posée par mirador, telle quelle.
func regleFournie(t *testing.T, nom string) Regle {
	t.Helper()
	for _, r := range ReglesMirador() {
		if r.Nom == nom {
			return r
		}
	}
	t.Fatalf("règle %s introuvable", nom)
	return Regle{}
}

// n° 11 : la série d'un événement est écrite par le serveur pendant 24 h. Si
// la machine était éteinte à ce moment-là, l'alerte restait ouverte pour
// toujours.
func TestEvenementPasseMachineMuette(t *testing.T) {
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Minute).Add(-6 * time.Hour)
	donnees, db := tsdbTest(t), baseTest(t)
	ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_cyber_suite", "instance", "srv1", "adresse", "203.0.113.5",
		"utilisateur", "root", "raison", "liste", "detail", "compte ajouté"), t0, t0.Add(time.Hour), time.Minute, func(time.Time) float64 { return 1 })
	if _, err := Enregistrer(ctx, db, []Regle{regleFournie(t, "SuiteSuspecte")}, "test", t0); err != nil {
		t.Fatal(err)
	}
	ici := t0.Add(-time.Hour)
	opt := Options{DB: db, Donnees: donnees, Maintenant: func() time.Time { return ici },
		DerniereDonnee: func(string) (time.Time, bool) { return t0.Add(30 * time.Minute), true }}
	m, err := Nouveau(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	m.EvaluerTout(ctx, t0.Add(time.Hour))
	if n := len(m.EnCours()); n != 1 {
		t.Fatalf("%d alerte(s) pendant l'événement", n)
	}
	// Serveur arrêté puis redémarré : la série n'est pas encore réécrite, ce
	// n'est pas une fin (sinon « Résolu » puis la même alerte de nouveau).
	ici = t0.Add(90 * time.Minute)
	if m, err = Nouveau(ctx, opt); err != nil {
		t.Fatal(err)
	}
	m.EvaluerTout(ctx, ici.Add(10*time.Second))
	if n := len(m.EnCours()); n != 1 {
		t.Errorf("alerte fermée au démarrage du serveur")
	}
	m.EvaluerTout(ctx, t0.Add(5*time.Hour))
	if n := len(m.EnCours()); n != 0 {
		t.Errorf("%d alerte(s) encore ouverte(s) 4 h après la fin de l'événement", n)
	}
}

// n° 11 : toutes les règles de cette famille, et celles déjà en base,
// corrigées une fois, sans toucher à celles que l'utilisateur a changées.
func TestCorrigerReglesEvenement(t *testing.T) {
	ctx := context.Background()
	db, t0 := baseTest(t), time.Now()
	var avant []Regle
	for nom := range reglesEvenement {
		r := regleFournie(t, nom)
		if r.Absence != AbsenceFermer {
			t.Errorf("%s posée avec « %s »", nom, r.Absence)
		}
		r.Absence = AbsenceGarder
		if nom == "AttaquesWeb" { // seuil changé : même mesure, corrigée
			r.Expr = strings.Replace(r.Expr, "50", "500", 1)
		}
		if nom == "SortieSuspecte" { // réécrite : à l'utilisateur
			r.Expr = "ma_mesure > 0"
		}
		if nom == "CompteModifie" {
			r.Absence = AbsenceOuvrir
		}
		avant = append(avant, r)
	}
	if _, err := Enregistrer(ctx, db, avant, "test", t0); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != len(avant)-2 {
		t.Fatalf("corrigées : %d sur %d, %v", n, len(avant), err)
	}
	l, err := ListerRegles(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range l {
		attendu := AbsenceFermer
		switch r.Nom {
		case "SortieSuspecte":
			attendu = AbsenceGarder
		case "CompteModifie":
			attendu = AbsenceOuvrir
		case "AttaquesWeb":
			if !strings.Contains(r.Expr, "500") {
				t.Errorf("seuil de l'utilisateur perdu : %s", r.Expr)
			}
		}
		if r.Absence != attendu {
			t.Errorf("%s : « %s »", r.Nom, r.Absence)
		}
	}
	// « Garder » remis par l'utilisateur : respecté au démarrage suivant.
	r := regleFournie(t, "SuiteSuspecte")
	r.Absence = AbsenceGarder
	if _, err := Enregistrer(ctx, db, []Regle{r}, "test", t0); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != 0 {
		t.Errorf("deuxième passage : %d, %v", n, err)
	}
}

// Mises à jour de sécurité en attente depuis 72 h : signalées aussi sur un PC
// éteint chaque nuit ; jamais à tort.
func TestAttenteLonguePCEteintLaNuit(t *testing.T) {
	ctx := context.Background()
	jour := time.Now().Truncate(24 * time.Hour).Add(-7 * 24 * time.Hour)
	for _, c := range []struct {
		nom string
		// allume : la machine envoie ; valeur < 0 : elle envoie, sans cette mesure.
		allume  func(time.Duration) bool
		valeur  func(time.Duration) float64
		attendu bool
	}{
		{"éteint chaque nuit", deJour, func(time.Duration) float64 { return 2 }, true},
		{"mesure revenue 30 min après le démarrage", deJour, func(d time.Duration) float64 {
			if d%(24*time.Hour) < 8*time.Hour+30*time.Minute {
				return -1
			}
			return 2
		}, true},
		{"mises à jour faites le 2e jour", deJour, func(d time.Duration) float64 {
			if d > 34*time.Hour && d < 60*time.Hour {
				return 0
			}
			return 2
		}, false},
		{"mesure disparue, machine allumée", func(time.Duration) bool { return true }, func(d time.Duration) float64 {
			if d > 34*time.Hour && d < 37*time.Hour {
				return -1
			}
			return 2
		}, false},
		{"éteint plus d'une journée", func(d time.Duration) bool { return deJour(d) && (d < 34*time.Hour || d > 60*time.Hour) },
			func(time.Duration) float64 { return 2 }, false},
	} {
		donnees, db := tsdbTest(t), baseTest(t)
		if _, err := Enregistrer(ctx, db, []Regle{regleFournie(t, "MisesAJourSecuriteEnAttente")}, "test", jour); err != nil {
			t.Fatal(err)
		}
		var derniere time.Time
		m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Maintenant: func() time.Time { return jour },
			DerniereDonnee: func(string) (time.Time, bool) { return derniere, !derniere.IsZero() }})
		if err != nil {
			t.Fatal(err)
		}
		active := false
		for d := 8 * time.Hour; d <= 90*time.Hour; d += 5 * time.Minute { // jusqu'au 4e jour, 18 h
			ts := jour.Add(d)
			if c.allume(d) {
				derniere = ts
				if v := c.valeur(d); v >= 0 {
					point(t, donnees, "apt_upgrades_security_pending", ts, v, "instance", "pc1")
				}
			}
			m.EvaluerTout(ctx, ts)
			for _, a := range m.EnCours() {
				if a.Etat == Active {
					active = true
					if !c.allume(d) && a.ActiveLe.Equal(ts) {
						t.Errorf("%s : alerte ouverte machine éteinte", c.nom)
					}
				}
			}
		}
		if active != c.attendu {
			t.Errorf("%s : alerte %v, attendu %v", c.nom, active, c.attendu)
		}
	}
}

func deJour(d time.Duration) bool {
	h := d % (24 * time.Hour)
	return h >= 8*time.Hour && h < 20*time.Hour
}

// Une règle courte ne change pas : machine muette pendant l'attente, le compte
// repart de zéro.
func TestAttenteCourteInchangee(t *testing.T) {
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Minute).Add(-6 * time.Hour)
	donnees, db := tsdbTest(t), baseTest(t)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "CpuHaut", Expr: "cpu > 1", Pour: Duree(time.Hour), Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	point(t, donnees, "cpu", t0, 5, "instance", "pc1")
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Maintenant: func() time.Time { return t0.Add(-time.Hour) },
		DerniereDonnee: func(string) (time.Time, bool) { return t0, true }})
	if err != nil {
		t.Fatal(err)
	}
	m.EvaluerTout(ctx, t0)
	m.EvaluerTout(ctx, t0.Add(10*time.Minute))
	if n := len(m.EnCours()); n != 0 {
		t.Errorf("attente courte gardée machine muette")
	}
}
