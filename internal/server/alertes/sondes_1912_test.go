// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"
)

// point : une valeur à un instant.
func point(t *testing.T, db *tsdb.DB, nom string, ts time.Time, v float64, etq ...string) {
	t.Helper()
	ecrirePoints(t, db, labels.FromStrings(append([]string{"__name__", nom}, etq...)...), ts, ts, time.Minute, func(time.Time) float64 { return v })
}

// Retour du 19/12 (SPEC § 244) : sonde réglée à 10 min. Avant : alerte au
// premier échec, fin 5 min plus tard (série disparue), puis de nouveau.
// Maintenant : alerte au 2e échec de suite, qui reste jusqu'au succès.
func TestSondeEnEchecRythmeLong(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-2 * time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "SondeEnEchec", Expr: ExprSondeEnEchec, Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	etq := []string{"instance", "lan", "sonde", "NAS", "type", "ping", "cible", "192.168.1.5"}
	essai := func(ts time.Time, ok bool, echecs float64) {
		point(t, donnees, "mirador_sonde_succes", ts, map[bool]float64{true: 1, false: 0}[ok], etq...)
		point(t, donnees, "mirador_sonde_echecs_suite", ts, echecs, etq...)
	}
	essai(t0, false, 1)
	essai(t0.Add(10*time.Minute), false, 2)
	essai(t0.Add(20*time.Minute), false, 3)
	essai(t0.Add(30*time.Minute), true, 0)
	rec := &recepteurTest{}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec,
		Sondes: func(context.Context) (map[string]SondeConnue, error) {
			return map[string]SondeConnue{"NAS": {Instance: "lan", Type: "ping", Cible: "192.168.1.5"}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	for _, c := range []struct {
		apres time.Duration
		actif bool
	}{
		{time.Minute, false},                    // un seul échec
		{7 * time.Minute, false},                // toujours un seul (et plus de point depuis 7 min)
		{10*time.Minute + 30*time.Second, true}, // deuxième échec
		{16 * time.Minute, true},                // pas de point depuis 6 min : l'alerte reste
		{25 * time.Minute, true},
		{30*time.Minute + 30*time.Second, false}, // succès
	} {
		m.EvaluerTout(ctx, t0.Add(c.apres))
		if actif := len(m.EnCours()) == 1 && m.EnCours()[0].Etat == Active; actif != c.actif {
			t.Fatalf("à +%s : active=%v, attendu %v (%v)", c.apres, actif, c.actif, m.EnCours())
		}
	}
	debuts, fins := 0, 0
	for _, e := range rec.vider() {
		switch e.Type {
		case "debut":
			debuts++
		case "fin":
			fins++
		}
	}
	if debuts != 1 || fins != 1 {
		t.Fatalf("un début et une fin attendus : %d, %d", debuts, fins)
	}
}

// Collecteur d'avant le compteur d'échecs : aucun succès depuis 100 s.
// Ancienne cible d'une sonde changée : ignorée.
func TestSondeEnEchecAncienCollecteurEtAncienneCible(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-2 * time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "SondeEnEchec", Expr: ExprSondeEnEchec, Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	vieux := []string{"instance", "lan", "sonde", "Web", "type", "http", "cible", "http://a/"}
	point(t, donnees, "mirador_sonde_succes", t0, 1, vieux...)
	point(t, donnees, "mirador_sonde_succes", t0.Add(time.Minute), 0, vieux...)
	point(t, donnees, "mirador_sonde_succes", t0.Add(2*time.Minute), 0, vieux...)
	// Sonde « Site » : cible changée de http://ancien/ (en échec) à http://nouveau/.
	point(t, donnees, "mirador_sonde_echecs_suite", t0, 3, "instance", "lan", "sonde", "Site", "type", "http", "cible", "http://ancien/")
	point(t, donnees, "mirador_sonde_echecs_suite", t0.Add(time.Minute), 0, "instance", "lan", "sonde", "Site", "type", "http", "cible", "http://nouveau/")
	rec := &recepteurTest{}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec,
		Sondes: func(context.Context) (map[string]SondeConnue, error) {
			return map[string]SondeConnue{"Web": {Instance: "lan", Type: "http", Cible: "http://a/"},
				"Site": {Instance: "lan", Type: "http", Cible: "http://nouveau/"}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	m.EvaluerTout(ctx, t0.Add(time.Minute+30*time.Second))
	if len(m.EnCours()) != 0 {
		t.Fatalf("un seul échec (ancien collecteur), ancienne cible : rien attendu : %v", m.EnCours())
	}
	m.EvaluerTout(ctx, t0.Add(2*time.Minute+50*time.Second))
	if ec := m.EnCours(); len(ec) != 1 || ec[0].Etiquettes.Get("sonde") != "Web" || ec[0].Etat != Active {
		t.Fatalf("ancien collecteur, deux échecs : alerte attendue : %v", ec)
	}
}

// Règle déjà en base avec l'expression d'avant : corrigée au démarrage,
// durée « pendant » d'1 min retirée ; une durée changée par l'utilisateur
// est gardée.
func TestCorrectionSondes1912(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	t0 := time.Now()
	if _, err := Enregistrer(ctx, db, []Regle{
		{Nom: "SondeEnEchec", Expr: ExprSondeEnEchec1912, Pour: Duree(time.Minute), Gravite: Critique, Active: true},
		{Nom: "SondeLente", Expr: exprSondeLente1912, Pour: Duree(5 * time.Minute), Gravite: Avertissement, Active: true},
		{Nom: "Perso", Expr: ExprSondeEnEchec1912, Pour: Duree(3 * time.Minute), Gravite: Critique, Active: true},
	}, "test", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := CorrigerRegles(ctx, db, t0); err != nil {
		t.Fatal(err)
	}
	rs, err := ListerRegles(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		switch r.Nom {
		case "SondeEnEchec":
			if r.Expr != ExprSondeEnEchec || r.Pour != 0 {
				t.Errorf("SondeEnEchec : %q pendant %v", r.Expr, r.Pour)
			}
		case "SondeLente":
			if r.Expr != ExprSondeLente || r.Pour != Duree(5*time.Minute) {
				t.Errorf("SondeLente : %q pendant %v", r.Expr, r.Pour)
			}
		case "Perso":
			if r.Expr != ExprSondeEnEchec || r.Pour != Duree(3*time.Minute) {
				t.Errorf("durée de l'utilisateur à garder : %q pendant %v", r.Expr, r.Pour)
			}
		}
	}
}
