// SPDX-License-Identifier: GPL-3.0-or-later

package gardien

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// Lancer (agent et collecteur, SPEC § 557) : relancée par le gardien
// installé ; ce que la tâche avait lancé avec son contexte s'arrête d'abord.
func TestLancer(t *testing.T) {
	var journal bytes.Buffer
	g := &Gardien{Journal: slog.New(slog.NewTextHandler(&journal, nil)), attendre: func(context.Context, time.Duration) bool { return true }}
	g.Installer()
	defer courant.Store(nil)
	var vieux context.Context
	n := 0
	Lancer(context.Background(), "SNMP : fw", func(ctx context.Context) {
		if n++; n == 1 {
			vieux = ctx
			var vide []int
			_ = vide[n]
		}
		if vieux.Err() == nil {
			t.Error("ce que la tâche avait lancé tourne encore")
		}
	})
	l, total := g.Etat()
	if n != 2 || total != 1 || l[0].Tache != "SNMP : fw" || !strings.Contains(journal.String(), "SNMP : fw") {
		t.Fatalf("%d passages, %+v", n, l)
	}
}

// Une ligne illisible après l'autre : une seule trace par minute, le compte
// reste juste.
func TestErreursRepetees(t *testing.T) {
	heure := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	g := &Gardien{heure: func() time.Time { return heure }}
	g.Installer()
	defer courant.Store(nil)
	rater := func(tache string) {
		defer Rattraper(tache)
		panic("x")
	}
	for range 1000 {
		rater("syslog")
	}
	rater("NetFlow") // une autre tâche a sa propre trace
	if l, total := g.Etat(); len(l) != 2 || total != 1001 {
		t.Fatalf("%d traces, %d erreurs", len(l), total)
	}
	heure = heure.Add(delaiRepetee)
	rater("syslog")
	if l, _ := g.Etat(); len(l) != 3 {
		t.Fatalf("une minute après : %d traces", len(l))
	}
}
