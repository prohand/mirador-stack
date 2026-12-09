// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/ipam"
)

// Revue du 09/12 : un réseau public coché pour le scan ping n'est jamais
// envoyé au collecteur (qui refuserait toute sa configuration).
func TestPingIPAMSeulementLAN(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	reg := ipam.Reglages{Actif: true, Ping: true, PingHeures: 6,
		PingReseaux: []string{"192.168.1.0/24", "203.0.113.0/24", "100.100.0.0/24"}}
	brut, err := avecPingIPAM(ctx, db, nil, "", reg)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Ping struct {
			Reseaux []string `json:"reseaux"`
		} `json:"ipam_ping"`
	}
	if err := json.Unmarshal(brut, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Ping.Reseaux) != 2 || m.Ping.Reseaux[0] != "192.168.1.0/24" || m.Ping.Reseaux[1] != "100.100.0.0/24" {
		t.Fatalf("réseaux envoyés : %v", m.Ping.Reseaux)
	}
}
