// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	srvconfig "mirador-stack/internal/server/config"
	"mirador-stack/internal/server/cyber"
)

// n° 64 : les événements de sécurité de la dernière minute sont écrits à
// l'arrêt du serveur (mise à jour, redémarrage).
func TestEvenementsEcritsALArret(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	cle := filepath.Join(dir, "cle")
	_ = os.WriteFile(cle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400)
	cfg := srvconfig.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "d"), cle
	s, err := Demarrer(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // premier tour des mesures internes passé
	s.evenements.Noter(cyber.Evenement{Type: cyber.Entree, Machine: "srv1", Adresse: "203.0.113.5", Dernier: time.Now()})
	s.Arreter()
	db, err := base.Ouvrir(filepath.Join(cfg.Donnees, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM cyber_evenements WHERE machine = 'srv1'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d événement écrit, %v", n, err)
	}
}
