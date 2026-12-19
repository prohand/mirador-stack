// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"strings"
	"testing"
)

// Revue du 19/12, SPEC § 245 : intervalle de collecte de 1 min au plus.
// Au-delà, la saisie est refusée ; un ancien réglage (jusqu'à 5 min) est
// ramené à 1 min au démarrage du serveur, avec sa ligne d'audit.
func TestIntervalleUneMinuteAuPlus(t *testing.T) {
	b := nouveauBanc(t)
	if err := DefinirConfig(ctx, b.db, "defaut", []byte(`{"intervalle":"1m"}`), "admin", t0); err != nil {
		t.Fatalf("1 min refusée : %v", err)
	}
	err := DefinirConfig(ctx, b.db, "defaut", []byte(`{"intervalle":"2m","intervalle_lent":"5m"}`), "admin", t0)
	if err == nil || !strings.Contains(err.Error(), "1 min au plus") {
		t.Fatalf("2 min acceptée : %v", err)
	}
	// Anciens réglages écrits directement (versions précédentes).
	for cle, doc := range map[string]string{
		"config_agent:groupe:lents": `{"intervalle":"5m","intervalle_lent":"10m","systemd":false}`,
		"config_agent:machine:7":    `{"intervalle":"90s"}`,
		"config_agent:machine:8":    `{"intervalle":"45s"}`,
	} {
		if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'ancien')`, cle, doc); err != nil {
			t.Fatal(err)
		}
	}
	p, err := CorrigerIntervalles(ctx, b.db, t0)
	if err != nil || strings.Join(p, ",") != "groupe:lents,machine:7" {
		t.Fatalf("portées corrigées : %v, %v", p, err)
	}
	lire := func(portee string) map[string]any {
		m, err := LireConfigPortee(ctx, b.db, portee)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := lire("groupe:lents"); m["intervalle"] != "1m" || m["intervalle_lent"] != "10m" || m["systemd"] != false {
		t.Errorf("groupe : %v", m)
	}
	if m := lire("machine:7"); m["intervalle"] != "1m" {
		t.Errorf("machine 7 : %v", m)
	}
	if m := lire("machine:8"); m["intervalle"] != "45s" {
		t.Errorf("machine 8 changée : %v", m)
	}
	var n int
	_ = b.db.QueryRow(`SELECT count(*) FROM audit WHERE qui = 'mirador'`).Scan(&n)
	if n != 2 {
		t.Errorf("%d lignes d'audit", n)
	}
	if p, err := CorrigerIntervalles(ctx, b.db, t0); err != nil || len(p) != 0 {
		t.Errorf("2e passage : %v, %v", p, err)
	}
}
