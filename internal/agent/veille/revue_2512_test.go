// SPDX-License-Identifier: GPL-3.0-or-later

package veille

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Revue du 25/12, n° 7 : dans un conteneur, un processus tué ailleurs sur
// l'hôte n'est pas signalé ; un processus du conteneur l'est.
func TestOOMDansUnConteneur(t *testing.T) {
	ancien := rythmeOOM
	rythmeOOM = 10 * time.Millisecond
	t.Cleanup(func() { rythmeOOM = ancien })
	proc, sys := t.TempDir(), t.TempDir()
	cgroup := filepath.Join(sys, "fs/cgroup")
	if err := os.MkdirAll(cgroup, 0o755); err != nil {
		t.Fatal(err)
	}
	// Remplacé d'un coup, comme le noyau le fait voir (jamais à moitié écrit).
	ecrire := func(chemin, contenu string) {
		if err := os.WriteFile(chemin+".neuf", []byte(contenu), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(chemin+".neuf", chemin); err != nil {
			t.Fatal(err)
		}
	}
	ecrire(filepath.Join(proc, "vmstat"), "a 1\noom_kill 3\n")
	ecrire(filepath.Join(cgroup, "memory.events"), "oom 0\noom_kill 0\n")
	recu := make(chan protocole.EvenementAgent, 4)
	v := &Veilleur{Proc: proc, Sys: sys, Conteneur: true, Signaler: func(e protocole.EvenementAgent) { recu <- e }}
	ctx, fin := context.WithCancel(context.Background())
	defer fin()
	go v.Tourner(ctx)
	time.Sleep(60 * time.Millisecond)
	ecrire(filepath.Join(proc, "vmstat"), "a 1\noom_kill 5\n")
	select {
	case e := <-recu:
		t.Fatalf("processus tué sur l'hôte signalé : %+v", e)
	case <-time.After(150 * time.Millisecond):
	}
	ecrire(filepath.Join(cgroup, "memory.events"), "oom 1\noom_kill 1\n")
	select {
	case e := <-recu:
		if e.Type != protocole.EvenementOOM || e.Texte != "1 processus tué(s)" {
			t.Errorf("événement : %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("processus du conteneur tué, rien de signalé")
	}
}
