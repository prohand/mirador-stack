// SPDX-License-Identifier: GPL-3.0-or-later

package gardien

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Une tâche qui échoue est relancée, de plus en plus tard, et l'autre ne
// voit rien (SPEC § 552).
func TestTourner(t *testing.T) {
	var journal bytes.Buffer
	var pauses []time.Duration
	prevenus := make(chan Incident, 10)
	g := &Gardien{Journal: slog.New(slog.NewTextHandler(&journal, nil)), Prevenir: func(i Incident) { prevenus <- i },
		attendre: func(_ context.Context, d time.Duration) bool { pauses = append(pauses, d); return true }}
	n := 0
	g.Tourner(t.Context(), "CrowdSec", false, func(context.Context) {
		if n++; n <= 7 {
			var l []int
			_ = l[n] //nolint:staticcheck // erreur voulue
		}
	})
	if n != 8 {
		t.Fatalf("%d passages, 8 attendus", n)
	}
	m := time.Minute
	if v := []time.Duration{time.Second, 10 * time.Second, m, 5 * m, 15 * m, 15 * m, 15 * m}; !slices.Equal(pauses, v) {
		t.Errorf("pauses : %v", pauses)
	}
	l, total := g.Etat()
	if total != 7 || len(l) != 7 || l[0].Tache != "CrowdSec" || !strings.Contains(l[0].Erreur, "index out of range [7]") {
		t.Errorf("incidents : %d %+v", total, l)
	}
	if s := journal.String(); !strings.Contains(s, "gardien_test.go") || !strings.Contains(s, "tache=CrowdSec") {
		t.Errorf("trace absente du journal : %s", s)
	}
	<-prevenus
	time.Sleep(20 * time.Millisecond)
	if len(prevenus) != 0 {
		t.Error("un seul message par heure et par tâche")
	}
}

// Après une heure tranquille, la relance redevient rapide et le message part.
func TestOubli(t *testing.T) {
	var pauses []time.Duration
	var messages atomic.Int32
	heure := time.Unix(1_800_000_000, 0)
	var fini sync.WaitGroup
	fini.Add(2)
	g := &Gardien{heure: func() time.Time { return heure }, Prevenir: func(Incident) { messages.Add(1); fini.Done() },
		attendre: func(_ context.Context, d time.Duration) bool { pauses = append(pauses, d); return true }}
	n := 0
	g.Tourner(t.Context(), "x", false, func(context.Context) {
		n++
		if n == 3 {
			heure = heure.Add(2 * time.Hour)
		}
		if n <= 3 {
			panic("texte lu")
		}
	})
	fini.Wait()
	if v := []time.Duration{time.Second, 10 * time.Second, time.Second}; !slices.Equal(pauses, v) || messages.Load() != 2 {
		t.Errorf("pauses %v, messages %d", pauses, messages.Load())
	}
	// Le texte d'une erreur maison peut contenir une donnée : jamais montré.
	if l, _ := g.Etat(); l[0].Erreur != "erreur de type string" {
		t.Errorf("erreur montrée : %q", l[0].Erreur)
	}
}

// Le serveur s'arrête : la tâche en pause ne repart pas.
func TestArretPendantLaPause(t *testing.T) {
	ctx, arreter := context.WithCancel(t.Context())
	g, n := &Gardien{}, 0
	fini := make(chan struct{})
	go func() {
		g.Tourner(ctx, "x", false, func(context.Context) { n++; panic(errors.New("raté")) })
		close(fini)
	}()
	time.Sleep(50 * time.Millisecond)
	arreter()
	select {
	case <-fini:
	case <-time.After(5 * time.Second):
		t.Fatal("la tâche ne s'arrête pas")
	}
	if n != 1 {
		t.Errorf("%d passages", n)
	}
}

// Une tâche essentielle n'est pas rattrapée : tout repart de zéro.
func TestEssentielle(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("erreur d'une tâche essentielle avalée")
		}
	}()
	(&Gardien{}).Tourner(t.Context(), "alertes", true, func(context.Context) { panic("raté") })
}

func TestRattraper(t *testing.T) {
	g := &Gardien{}
	g.Installer()
	defer courant.Store(nil)
	var err error
	var wg sync.WaitGroup
	wg.Go(func() {
		defer RattraperErreur("recherche", &err)
		var m map[string]int
		m["a"] = 1
	})
	wg.Go(func() {
		defer Rattraper("DNS public")
		panic("raté")
	})
	wg.Wait()
	if err == nil || !strings.Contains(err.Error(), "nil map") {
		t.Errorf("erreur : %v", err)
	}
	if _, n := g.Etat(); n != 2 {
		t.Errorf("%d incidents", n)
	}
	// Rien à rattraper : rien de changé.
	err = nil
	func() { defer RattraperErreur("x", &err) }()
	if _, n := g.Etat(); err != nil || n != 2 {
		t.Error("incident inventé")
	}
}

func TestIncidentsBornes(t *testing.T) {
	g := &Gardien{}
	for range incidentsMax + 20 {
		g.noter("x", "y", nil)
	}
	if l, n := g.Etat(); len(l) != incidentsMax || n != incidentsMax+20 {
		t.Errorf("%d gardés, %d comptés", len(l), n)
	}
}
