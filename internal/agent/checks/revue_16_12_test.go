// SPDX-License-Identifier: GPL-3.0-or-later

package checks

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Le moteur est une tâche de fond de l'agent (agent.tacheFond) : lancé par
// agent.Tourner avec son contexte.
var _ interface{ Tourner(context.Context) } = (*Moteur)(nil)

// Revue du 16/12, SPEC § 230 : la tâche de fond des checks s'arrête avec
// le contexte de l'agent. Avant, le premier Collecter la lançait avec
// context.Background() : elle ne s'arrêtait jamais (service Windows
// relancé dans le même processus : checks en double).
func TestChecksArretesAvecAgent(t *testing.T) {
	m := Nouveau([]config.Check{{Type: "tcp", Nom: "a", Cible: "192.0.2.10:22"}}, "/proc")
	m.periode = 6 * time.Millisecond // un tour toutes les 1 ms
	var faits atomic.Int64
	m.faire = func(context.Context, config.Check) resultat {
		faits.Add(1)
		return resultat{ok: true}
	}
	// Collecter seul ne lance rien.
	b := metrics.NewBatch(16, nil)
	_ = m.Collecter(b)
	time.Sleep(30 * time.Millisecond)
	if n := faits.Load(); n != 0 {
		t.Fatalf("Collecter a lancé %d checks hors de la tâche de l'agent", n)
	}
	ctx, arreter := context.WithCancel(context.Background())
	fini := make(chan struct{})
	go func() { m.Tourner(ctx); close(fini) }()
	// Deuxième appel : rien de plus (une seule boucle).
	go m.Tourner(ctx)
	for i := 0; i < 200 && faits.Load() < 3; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if faits.Load() < 3 {
		t.Fatal("tâche de fond pas lancée par Tourner")
	}
	_ = m.Collecter(b)
	arreter()
	select {
	case <-fini:
	case <-time.After(2 * time.Second):
		t.Fatal("Tourner ne s'arrête pas avec le contexte")
	}
	avant := faits.Load()
	time.Sleep(50 * time.Millisecond)
	if apres := faits.Load(); apres != avant {
		t.Errorf("checks encore faits après l'arrêt de l'agent : %d → %d", avant, apres)
	}
}

// Revue du 16/12, SPEC § 230 : chaque « contient » nouveau ou changé
// compte. Avant, trois textes changés dans la même configuration passaient
// ensemble à la fin du délai (trois questions en une heure).
func TestContientUnChangementParHeure(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	chk := func(nom, texte string) config.Check {
		return config.Check{Type: "http", Nom: nom, Cible: "http://192.0.2.10/", Contient: texte}
	}
	a, b := chk("a", "x"), chk("b", "y")
	etat := etatContient{Le: t0.Unix(), Valeurs: map[string]string{cleContient(a): "x", cleContient(b): "y"}}
	recus := []config.Check{chk("a", "x2"), chk("b", "y2"), chk("c", "z")}

	// Deux heures après le dernier changement : un seul passe (a).
	h := t0.Add(2 * time.Hour)
	eff, actifs, nouvel, revoir := filtrerContient(recus, etat, h)
	if eff[0].Contient != "x2" || eff[1].Contient != "y" || actifs[2] || nouvel.Le != h.Unix() || !revoir.Equal(h.Add(time.Hour)) {
		t.Fatalf("1re heure : %q %q actif c=%v le=%d revoir=%v", eff[0].Contient, eff[1].Contient, actifs[2], nouvel.Le, revoir)
	}
	// Une demi-heure plus tard : rien de plus.
	eff, actifs, _, _ = filtrerContient(recus, nouvel, h.Add(30*time.Minute))
	if eff[1].Contient != "y" || actifs[2] {
		t.Fatalf("changement accepté avant l'heure : %q %v", eff[1].Contient, actifs[2])
	}
	// Heure suivante : b ; puis c.
	h = h.Add(time.Hour)
	eff, actifs, nouvel, revoir = filtrerContient(recus, nouvel, h)
	if eff[1].Contient != "y2" || actifs[2] || revoir.IsZero() {
		t.Fatalf("2e heure : %q %v %v", eff[1].Contient, actifs[2], revoir)
	}
	h = h.Add(time.Hour)
	_, actifs, nouvel, revoir = filtrerContient(recus, nouvel, h)
	if !actifs[2] || !revoir.IsZero() || len(nouvel.Valeurs) != 3 {
		t.Fatalf("3e heure : %v %v %v", actifs[2], revoir, nouvel.Valeurs)
	}
	// Première fois sur la machine (rien d'accepté avant) : tout passe.
	_, actifs, nouvel, revoir = filtrerContient(recus, etatContient{}, t0)
	if !actifs[0] || !actifs[1] || !actifs[2] || !revoir.IsZero() || nouvel.Le != t0.Unix() {
		t.Fatalf("installation : %v %v %d", actifs, revoir, nouvel.Le)
	}
	// Même check en double avec un autre texte : pas de question en plus,
	// l'état garde le texte accepté.
	double := []config.Check{chk("a", "x"), chk("a", "autre")}
	eff, _, nouvel, _ = filtrerContient(double, etat, t0.Add(10*time.Minute))
	if eff[1].Contient != "x" || nouvel.Valeurs[cleContient(a)] != "x" {
		t.Fatalf("double : %q %v", eff[1].Contient, nouvel.Valeurs)
	}
}
