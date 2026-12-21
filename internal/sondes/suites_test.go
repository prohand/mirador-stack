// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// SPEC § 274 : une sonde en panne garde son compte d'échecs quand elle est
// relancée ou quand le programme redémarre (avant : « résolu » puis nouvelle
// alerte à chaque réglage reçu).
func TestSuitesGardees(t *testing.T) {
	f := filepath.Join(t.TempDir(), "sondes-suites.json")
	// Rien n'écoute sur ce port : chaque essai rate.
	s := Sonde{Nom: "morte", Type: TCP, Cible: "127.0.0.1:1", Intervalle: "1h"}
	unEssai := func(su *Suites) Resultat {
		ctx, fin := context.WithTimeout(context.Background(), 10*time.Second)
		defer fin()
		signal := make(chan struct{}, 1)
		signal <- struct{}{}
		faits := make(chan Resultat, 1)
		go Tourner(ctx, s, Options{Maintenant: signal, Suites: su}, func(_ Sonde, r Resultat) { faits <- r })
		select {
		case r := <-faits:
			return r
		case <-ctx.Done():
			t.Fatal("pas d'essai")
			return Resultat{}
		}
	}
	t0 := time.Now()
	su := OuvrirSuites(f, t0)
	for i := 1; i <= 2; i++ {
		if r := unEssai(su); r.EchecsSuite != i {
			t.Fatalf("essai %d : %d échecs de suite", i, r.EchecsSuite)
		}
	}
	su.ecrire()
	// Redémarrage : le compte continue.
	if r := unEssai(OuvrirSuites(f, t0)); r.EchecsSuite != 3 {
		t.Errorf("après redémarrage : %d échecs de suite, 3 attendus", r.EchecsSuite)
	}
	// Trop vieux : oublié ; sonde revenue : effacée ; sans fichier : zéro.
	if n := OuvrirSuites(f, t0.Add(suiteMax+time.Hour)).lire(s); n != 0 {
		t.Errorf("compte trop vieux gardé : %d", n)
	}
	su.noter(s, 0, t0)
	su.ecrire()
	if n := OuvrirSuites(f, t0).lire(s); n != 0 {
		t.Errorf("sonde revenue : %d", n)
	}
	var aucun *Suites
	aucun.noter(s, 3, t0)
	if aucun.lire(s) != 0 {
		t.Error("nil")
	}
}
