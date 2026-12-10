// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"testing"
	"time"
)

// « Vérifier maintenant » (SPEC § 184) : seul le premier lot de métriques
// reçu APRÈS l'accusé de l'agent compte (un envoi déjà en route ne fait
// pas croire au résultat), une seule fois, et moins d'une minute après la
// demande.
func TestMetriquesApresVerification(t *testing.T) {
	const id = 987654
	t.Cleanup(func() { OublierVerification(id) })
	t0 := time.Now()
	if MetriquesRecues(id, t0) {
		t.Fatal("sans demande")
	}
	DemanderVerification(id, t0)
	if MetriquesRecues(id, t0.Add(time.Second)) {
		t.Error("lot reçu avant l'accusé compté")
	}
	noterAccuse(id, t0.UnixNano()-1) // ancien numéro : pas un accusé
	if MetriquesRecues(id, t0.Add(time.Second)) {
		t.Error("accusé d'une ancienne demande compté")
	}
	noterAccuse(id, t0.UnixNano())
	if !MetriquesRecues(id, t0.Add(2*time.Second)) {
		t.Fatal("relevé demandé non vu")
	}
	if MetriquesRecues(id, t0.Add(3*time.Second)) {
		t.Error("compté deux fois")
	}
	if got := ReleveVerifDe(id); !got.Equal(time.Unix(0, t0.Add(2*time.Second).UnixNano())) {
		t.Errorf("heure du relevé : %v", got)
	}
	// Nouvelle demande : tout repart de zéro ; trop tard : ignoré.
	t1 := t0.Add(time.Minute)
	DemanderVerification(id, t1)
	if !ReleveVerifDe(id).IsZero() {
		t.Error("relevé de l'ancienne demande gardé")
	}
	noterAccuse(id, t1.UnixNano())
	if MetriquesRecues(id, t1.Add(2*time.Minute)) {
		t.Error("relevé reçu plus d'une minute après compté")
	}
}

// Coût ajouté à chaque lot de métriques reçu (SPEC § 184).
func BenchmarkMetriquesRecues(b *testing.B) {
	t0 := time.Now()
	for i := range int64(50) { // 50 machines, dont une en vérification
		DemanderVerification(1_000_000+i, t0)
		OublierVerification(1_000_000 + i)
	}
	DemanderVerification(1_000_000, t0)
	b.Cleanup(func() { OublierVerification(1_000_000) })
	b.ReportAllocs()
	for b.Loop() {
		MetriquesRecues(1_000_001, t0)
	}
}
