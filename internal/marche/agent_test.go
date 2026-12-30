// SPDX-License-Identifier: GPL-3.0-or-later

package marche

import (
	"os"
	"testing"
	"time"
)

// Agent et collecteur (SPEC § 558) : rien n'est écrit entre deux démarrages ;
// pause au troisième arrêt imprévu en 5 minutes, jamais après des arrêts
// demandés.
func TestAgentEnBoucle(t *testing.T) {
	d := t.TempDir()
	ouvrir := func(t1 time.Time) *Suivi {
		t.Helper()
		s, _, err := OuvrirAgent(d, "1", t1)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := ouvrir(t0)
	if s.Pause(t0) != 0 {
		t.Fatal("pause au premier démarrage")
	}
	for i := 1; i <= 3; i++ {
		h := t0.Add(time.Duration(i) * 15 * time.Second)
		s = ouvrir(h)
		a := s.Arrets()[0]
		if a.Cause != Inconnu || a.Repris != h.Unix() {
			t.Fatalf("arrêt %d : %+v", i, a)
		}
		if p := s.Pause(h); (p > 0) != (i == 3) {
			t.Fatalf("après %d arrêts : pause %v", i, p)
		}
	}
	// Les 5 minutes passées, un nouvel arrêt n'est plus une boucle.
	h := t0.Add(10 * time.Minute)
	if s = ouvrir(h); s.Pause(h) != 0 {
		t.Error("pause pour un arrêt seul")
	}
	// Redémarrages demandés (configuration, mise à jour) : jamais de pause.
	d = t.TempDir()
	s = ouvrir(t0)
	for i := 1; i <= 6; i++ {
		h := t0.Add(time.Duration(i) * 15 * time.Second)
		if err := s.Arreter(h); err != nil {
			t.Fatal(err)
		}
		if s = ouvrir(h); s.Pause(h) != 0 {
			t.Fatal("pause après des arrêts demandés")
		}
	}
	// Dossier perdu ou illisible : le programme démarre quand même.
	if s, _, _ := OuvrirAgent(d+"/absent", "1", t0); s.Pause(t0) != 0 || len(s.Arrets()) != 0 {
		t.Error("dossier absent")
	}
	if _, err := os.Stat(d + "/absent"); !os.IsNotExist(err) {
		t.Error("dossier créé")
	}
}
