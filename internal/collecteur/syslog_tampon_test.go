// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Revue du 29/11 (A3) : le collecteur a son propre dossier de tampon
// disque (pas celui de l'agent, où son service ne peut pas écrire), avec
// le même quota que l'agent.
func TestConfigDefautTampon(t *testing.T) {
	c := ConfigDefaut()
	if c.DossierTampon != "/var/lib/mirador-collector/tampon" || c.TamponDisque != 20<<20 {
		t.Fatalf("tampon disque : %q, %d octets", c.DossierTampon, c.TamponDisque)
	}
}

// Revue du 29/11 (A3) : la file syslog déborde sur disque, ce qui reste en
// mémoire à l'arrêt y est sauvé et repart au démarrage suivant ; ses
// compteurs portent les mêmes noms que ceux des logs de l'agent.
func TestSyslogTamponDisque(t *testing.T) {
	journal := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := ConfigDefaut()
	cfg.Nom, cfg.URLLogs = "collecteur-lan", "https://mirador.exemple.invalid/api/agent/v1/logs"
	cfg.FichierConfigDistante = filepath.Join(t.TempDir(), "config-distante.json")
	cfg.DossierTampon = t.TempDir()
	cfg.Collecteur = config.Collecteur{Equipements: []string{"nas"}, Syslog: &config.Syslog{Ecoute: "192.168.1.10:6514",
		NomCertificat: "syslog.lan.exemple.org", Emetteurs: []config.Emetteur{{Adresse: "192.168.1.20", Machine: "nas"}}}}
	s, err := NouveauSyslog(cfg, "token", journal)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Collecteur.Syslog.Certificat = signer(t, s.CSR)
	s, err = NouveauSyslog(cfg, "token", journal)
	if err != nil || s.file == nil {
		t.Fatalf("syslog avec certificat : %v", err)
	}
	s.ActiverTamponDisque()
	for _, lot := range []string{"lot-1", "lot-2", "lot-3"} {
		s.file.Ajouter([]byte(lot))
	}
	// Compteurs de la file (avant l'arrêt : 3 lots en mémoire).
	b := metrics.NewBatch(64, nil)
	b.Reset(0)
	_ = s.Collecter(b)
	vus := map[string]float64{}
	for _, x := range b.Samples[:b.Len()] {
		nom := x.Name
		if x.N > 0 {
			nom += "{" + x.Labels[0].Value + "}"
		}
		vus[nom] = x.Value
	}
	for _, nom := range []string{"mirador_logs_queue_batches", "mirador_logs_queue_bytes", "mirador_logs_queue_dropped_total",
		"mirador_logs_send_total{ok}", "mirador_logs_send_total{error}", "mirador_logs_send_total{rejected}",
		"mirador_logs_sent_bytes_total", "mirador_agent_tampon_disque_octets{logs}"} {
		if _, ok := vus[nom]; !ok {
			t.Errorf("série %s absente : %v", nom, vus)
		}
	}
	if vus["mirador_logs_queue_batches"] != 3 || vus["mirador_logs_queue_bytes"] != 15 {
		t.Errorf("file : %v lots, %v octets", vus["mirador_logs_queue_batches"], vus["mirador_logs_queue_bytes"])
	}

	// Arrêt (serveur injoignable) : les lots vont sur disque.
	s.Sauver()
	fichiers, err := os.ReadDir(filepath.Join(cfg.DossierTampon, "logs"))
	if err != nil || len(fichiers) != 3 {
		t.Fatalf("lots sur disque : %d (%v)", len(fichiers), err)
	}
	if n := s.file.OctetsDisque(); n != 15 {
		t.Errorf("octets sur disque : %d", n)
	}
	// Redémarrage : les lots sauvés partent en premier, dans l'ordre.
	s2, err := NouveauSyslog(cfg, "token", journal)
	if err != nil {
		t.Fatal(err)
	}
	s2.ActiverTamponDisque()
	if p := s2.file.Premier(); string(p) != "lot-1" {
		t.Fatalf("premier lot après redémarrage : %q", p)
	}

	// Sans syslog configuré (nil) : rien, sans panique.
	var rien *Syslog
	rien.ActiverTamponDisque()
	rien.Sauver()
}
