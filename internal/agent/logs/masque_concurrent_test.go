// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"strings"
	"sync"
	"testing"
)

// Revue du 17/12 : un même masqueur appelé par plusieurs goroutines (trafic
// web : une par source) masque toujours ; -race ne signale rien.
func TestMasquerConcurrent(t *testing.T) {
	m, err := NewMasqueur(tousModeles, nil)
	if err != nil {
		t.Fatal(err)
	}
	lignes := []string{
		"GET /api?token=eyJhbGciOi.abc.def&x=1",
		"login ok user=bob password=Sup3rS3cret! from 10.0.0.1",
		"ligne sans rien de sensible avec un mot assez long pour le tampon",
	}
	var wg sync.WaitGroup
	var fuites sync.Map
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 2000 {
				l := lignes[(g+i)%len(lignes)]
				if r := m.Masquer(l); strings.Contains(r, "eyJhbGciOi") || strings.Contains(r, "Sup3rS3cret") {
					fuites.Store(r, true)
				}
			}
		}()
	}
	wg.Wait()
	fuites.Range(func(k, _ any) bool { t.Errorf("non masquée : %q", k); return true })
	if n := m.Masquees.Load(); n == 0 || n > 16000 {
		t.Errorf("compteur : %d", n)
	}
}
