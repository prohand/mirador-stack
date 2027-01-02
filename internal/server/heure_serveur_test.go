// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/stockage"
)

// L'heure du serveur avance de 30 jours puis revient, avec trois machines à
// l'heure : rien n'est rangé dans le futur, rien n'est effacé, et les mesures
// passent toujours après (SPEC § 625).
func TestHeureDuServeurFausse(t *testing.T) {
	var ecart atomic.Int64
	avant := heuresure.HorlogeMachine
	heuresure.HorlogeMachine = func() time.Time { return time.Now().Add(time.Duration(ecart.Load())) }
	t.Cleanup(func() { heuresure.HorlogeMachine = avant })

	dir := t.TempDir()
	cle := filepath.Join(dir, "cle")
	if err := os.WriteFile(cle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaut()
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cle
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	s, err := Demarrer(t.Context(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	ctx := t.Context()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO audit(le, qui, action, objet) VALUES (?, 'admin', 'essai', 'ancienne')`,
		time.Now().AddDate(0, 0, -300).Unix()); err != nil {
		t.Fatal(err)
	}
	ligne := func(quand time.Time) {
		t.Helper()
		if err := s.jx.Ecrire(ctx, []stockage.Ligne{{T: quand.UnixMilli(), Msg: "essai"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.jx.Vider(); err != nil {
			t.Fatal(err)
		}
	}
	ligne(time.Now())

	ecart.Store(int64(120 * 24 * time.Hour))
	parc := func() {
		for i := range int64(3) {
			heuresure.Noter(i+1, time.Now())
		}
	}
	parc()
	if e := heuresure.EtatCourant(); !e.Douteuse || heuresure.Indecise() {
		t.Fatalf("heure fausse pas vue : %+v", e)
	}
	// Ce que font les tâches de fond pendant ce temps.
	i := &interne{s: s}
	i.tour(ctx, heuresure.Maintenant())
	if err := s.jx.Purger(); err != nil {
		t.Fatal(err)
	}
	ligne(heuresure.Maintenant())
	if a := s.met.Avance(); a > time.Minute {
		t.Errorf("mesures rangées dans le futur : %s", a)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM audit WHERE objet = 'ancienne'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("journal d'audit effacé (%d, %v)", n, err)
	}
	if p := s.jx.PlusAncien(); p.IsZero() || time.Since(p) > 2*time.Hour {
		t.Errorf("logs effacés : plus ancien %v", p)
	}

	ecart.Store(0)
	if heuresure.EtatCourant().Douteuse || !heuresure.PurgePermise() {
		t.Error("retour à l'heure pas vu")
	}
	avantPoints := s.met.Points.Load()
	serie := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: "x"}}, Points: []stockage.Point{{T: time.Now().UnixMilli(), V: 1}}}
	if err := s.met.Ecrire(ctx, []stockage.Serie{serie}); err != nil || s.met.Points.Load() == avantPoints {
		t.Errorf("mesure refusée après le retour : %v", err)
	}
}
