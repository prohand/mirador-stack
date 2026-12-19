// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Retour du 04/12 : l'alerte d'une sonde supprimée doit se fermer tout de
// suite (avant : jusqu'à 5 min, la dernière valeur restant lisible), et ne
// pas revenir à l'évaluation suivante. « Garder » ne la retient pas.
func TestSondeSupprimeeFermeeToutDeSuite(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "SondeEnEchec", Expr: `max by (instance, sonde) (mirador_sonde_succes) == 0`,
		Pour: Duree(time.Minute), Garder: Duree(10 * time.Minute), Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	for _, nom := range []string{"Site", "Autre"} {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_sonde_succes", "instance", "lan", "sonde", nom),
			t0, t0.Add(3*time.Minute), 30*time.Second, func(time.Time) float64 { return 0 })
	}
	var mu sync.Mutex
	existe := map[string]SondeConnue{"Site": {}, "Autre": {}}
	sondes := func(context.Context) (map[string]SondeConnue, error) {
		mu.Lock()
		defer mu.Unlock()
		c := map[string]SondeConnue{}
		for k, v := range existe {
			c[k] = v
		}
		return c, nil
	}
	rec := &recepteurTest{}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec, Sondes: sondes})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	m.EvaluerTout(ctx, t0.Add(time.Minute))
	m.EvaluerTout(ctx, t0.Add(3*time.Minute))
	if evs := rec.vider(); len(evs) != 2 {
		t.Fatalf("2 débuts attendus : %v", evs)
	}

	// Suppression de « Site » : fin tout de suite, « Autre » reste.
	mu.Lock()
	delete(existe, "Site")
	mu.Unlock()
	m.SondesChangees(ctx)
	evs := rec.vider()
	if len(evs) != 1 || evs[0].Type != "fin" || evs[0].Alerte.Etiquettes.Get("sonde") != "Site" {
		t.Fatalf("fin de Site attendue : %v", evs)
	}
	if ec := m.EnCours(); len(ec) != 1 || ec[0].Etiquettes.Get("sonde") != "Autre" {
		t.Fatalf("en cours : %v", ec)
	}
	// Évaluation suivante : la dernière valeur de « Site » est encore
	// lisible (moins de 5 min), mais l'alerte ne revient pas.
	m.EvaluerTout(ctx, t0.Add(3*time.Minute+30*time.Second))
	m.EvaluerTout(ctx, t0.Add(5*time.Minute))
	if evs := rec.vider(); len(evs) != 0 || len(m.EnCours()) != 1 {
		t.Fatalf("Site ne doit pas revenir : %v, %v", evs, m.EnCours())
	}
	// En base : l'alerte de Site est résolue.
	h, err := Historique(ctx, db, 10)
	if err != nil {
		t.Fatal(err)
	}
	resolue := false
	for _, a := range h {
		if a.Etiquettes.Get("sonde") == "Site" && a.Etat == Resolue {
			resolue = true
		}
	}
	if !resolue {
		t.Fatalf("Site non résolue en base : %v", h)
	}
}

// Liste des sondes illisible : rien n'est fermé à tort.
func TestSondesIllisiblesRienFerme(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "SondeEnEchec", Expr: `max by (instance, sonde) (mirador_sonde_succes) == 0`,
		Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_sonde_succes", "instance", "lan", "sonde", "Site"),
		t0, t0.Add(time.Minute), 30*time.Second, func(time.Time) float64 { return 0 })
	panne := errors.New("base indisponible")
	rec := &recepteurTest{}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec,
		Sondes: func(context.Context) (map[string]SondeConnue, error) { return nil, panne }})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	m.EvaluerTout(ctx, t0.Add(time.Minute))
	m.SondesChangees(ctx)
	if evs := rec.vider(); len(evs) != 1 || evs[0].Type != "debut" || len(m.EnCours()) != 1 {
		t.Fatalf("l'alerte doit rester : %v", evs)
	}
}
