// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// NetFlow (SPEC § 146) : désactivé par défaut ; exportateur d'un équipement
// non rattaché ignoré ; écoute impossible réessayée, erreur écrite une fois ;
// toutes les séries présentes.
func TestNetFlowChaine(t *testing.T) {
	journal := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.DefautCollecteur()
	cfg.Nom, cfg.Serveur = "collecteur-lan", "https://mirador.exemple.invalid"
	if n, err := NouveauNetFlow(cfg, "token", journal); n != nil || err != nil {
		t.Fatalf("NetFlow sans configuration : %v %v", n, err)
	}
	cfg.Collecteur = config.Collecteur{Equipements: []string{"fw"}, NetFlow: &config.NetFlow{Ecoute: "192.168.77.10:2055",
		Exportateurs: []config.Exportateur{{Adresse: "192.168.77.1", Machine: "fw"}, {Adresse: "192.168.77.2", Machine: "detache"}}}}
	sansServeur := cfg
	sansServeur.Serveur = ""
	if _, err := NouveauNetFlow(sansServeur, "token", journal); err == nil {
		t.Error("NetFlow sans adresse du serveur accepté")
	}
	var log tamponSur
	n, err := NouveauNetFlow(cfg, "token", slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "detache") {
		t.Error("exportateur non rattaché pas signalé")
	}
	if n.exp.URL != "https://mirador.exemple.invalid/api/agent/v1/trafic" {
		t.Errorf("adresse d'envoi : %s", n.exp.URL)
	}
	// 192.168.77.10 n'est pas une adresse de cette machine : écoute impossible.
	n.reessai = 100 * time.Millisecond
	ctx, fin := context.WithCancel(context.Background())
	fini := make(chan struct{})
	go func() { n.Tourner(ctx); close(fini) }()
	time.Sleep(600 * time.Millisecond)
	fin()
	<-fini
	if c := strings.Count(log.String(), "nouvel essai toutes les 30 s"); c != 1 {
		t.Errorf("erreur écrite %d fois (une attendue) : %s", c, log.String())
	}
	b := metrics.NewBatch(64, nil)
	b.Reset(0)
	if err := n.Collecter(b); err != nil {
		t.Fatal(err)
	}
	vues := map[string]bool{}
	for _, e := range b.Samples[:b.Len()] {
		vues[e.Name] = true
		if e.Name == "mirador_collecteur_netflow_ecoute" && e.Value != 0 {
			t.Error("écoute marquée ouverte")
		}
	}
	for _, nom := range []string{"mirador_collecteur_netflow_ecoute", "mirador_collecteur_netflow_paquets_total",
		"mirador_collecteur_netflow_refus_total", "mirador_collecteur_netflow_flux_recus_total", "mirador_collecteur_netflow_flux_total",
		"mirador_collecteur_netflow_flux_ignores_total", "mirador_collecteur_netflow_sans_modele_total", "mirador_collecteur_netflow_modeles",
		"mirador_collecteur_netflow_lignes_perdues_total", "mirador_collecteur_netflow_adresses", "mirador_collecteur_netflow_file",
		"mirador_collecteur_netflow_resumes_total"} {
		if !vues[nom] {
			t.Errorf("série %s absente", nom)
		}
	}
	if b.Ignored > 0 {
		t.Errorf("%d points ignorés par le lot", b.Ignored)
	}
}
