// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"mirador-stack/internal/agent"
	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/collecteur"
)

// Revue du 29/11 (A3) : le collecteur active le tampon disque (son propre
// dossier, 20 Mio par défaut) ; à l'arrêt pendant une coupure, les lots en
// mémoire y sont sauvés au lieu d'être perdus.
func TestTamponDisqueCollecteur(t *testing.T) {
	// Fichier de configuration sans réglage de tampon : dossier du collecteur.
	conf := ecrireConf(t, "MIRADOR_NOM=collecteur-test\nMIRADOR_SERVEUR=https://mirador.exemple.invalid\n")
	cfg, err := config.LireFichierDepuis(conf, collecteur.ConfigDefaut())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DossierTampon != collecteur.DossierTampon || cfg.TamponDisque != 20<<20 {
		t.Fatalf("défaut : %q %d", cfg.DossierTampon, cfg.TamponDisque)
	}
	// Dossier changé dans le fichier : respecté.
	dossier := t.TempDir()
	conf = ecrireConf(t, "MIRADOR_NOM=collecteur-test\nMIRADOR_SERVEUR=https://mirador.exemple.invalid\nMIRADOR_DOSSIER_TAMPON="+dossier+"\n")
	if cfg, err = config.LireFichierDepuis(conf, collecteur.ConfigDefaut()); err != nil || cfg.DossierTampon != dossier {
		t.Fatalf("dossier réglé : %q %v", cfg.DossierTampon, err)
	}
	journal := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := agent.NouveauAvec(cfg, "", journal, agent.Options{Job: collecteur.Job})
	activerTampons(a, nil) // sans syslog : métriques seulement
	a.File().Ajouter([]byte("lot-de-metriques"))
	sauver(a, nil)
	fichiers, err := os.ReadDir(filepath.Join(dossier, "metriques"))
	if err != nil || len(fichiers) != 1 {
		t.Fatalf("lots sauvés sur disque : %d (%v)", len(fichiers), err)
	}
	if lots, _, _ := a.File().Etat(); lots != 0 {
		t.Errorf("lots encore en mémoire : %d", lots)
	}
}
