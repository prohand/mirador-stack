// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"strings"
	"testing"
	"time"
)

// casse : remet l'état laissé par un renommage d'avant la revue du 25/12
// (relevés à l'ancien nom).
func casse(t *testing.T, b *banc, portee, doc string) {
	t.Helper()
	if _, err := b.db.Exec(`UPDATE reglages SET valeur = ? WHERE cle = ?`, doc, prefixeConfig+portee); err != nil {
		t.Fatal(err)
	}
}

// N° 1, réparation au démarrage : relevés restés à l'ancien nom.
func TestRevue2512ReparerReleves(t *testing.T) {
	b, id := bancReleves(t)
	portee := "machine:" + itoa(id)
	normal := b.reglage(prefixeConfig + portee)
	if l, err := ReparerReleves(ctx, b.db, t0); err != nil || len(l) != 0 {
		t.Fatalf("rien à réparer : %v %v", l, err)
	}
	for _, n := range []string{"tmp", "pare-feu"} { // deux renommages
		nom := map[string]string{"tmp": "fw", "pare-feu": "tmp"}[n]
		if err := Renommer(ctx, b.db, nom, n, "admin", t0); err != nil {
			t.Fatal(err)
		}
	}
	casse(t, b, portee, normal)
	l, err := ReparerReleves(ctx, b.db, t0.Add(time.Minute))
	if err != nil || strings.Join(l, ",") != "fw → pare-feu" {
		t.Fatalf("réparés : %v %v", l, err)
	}
	d, _, _ := ConfigMachine(ctx, b.db, id)
	if cite(string(d), "pare-feu") != nbRelevesFw || cite(string(d), "fw2") != 3 {
		t.Errorf("relevés : %s", d)
	}
	var n int
	_ = b.db.QueryRow(`SELECT count(*) FROM audit WHERE action = 'config_agent' AND qui = 'mirador'`).Scan(&n)
	if n != 1 {
		t.Errorf("%d lignes d'audit", n)
	}
	// Une seule fois.
	if l, err := ReparerReleves(ctx, b.db, t0); err != nil || len(l) != 0 {
		t.Errorf("deuxième démarrage : %v %v", l, err)
	}
	// Déjà ressaisi à la main au nouveau nom : l'ancien ne le double pas.
	casse(t, b, portee, `{"collecteur":{"snmp":[{"machine":"fw","adresse":"192.168.1.1","prereglage":"standard","version":"2c","communaute":"c"},{"machine":"pare-feu","adresse":"192.168.1.9","prereglage":"standard","version":"2c","communaute":"c"}]}}`)
	if l, err := ReparerReleves(ctx, b.db, t0); err != nil || len(l) != 0 {
		t.Errorf("ressaisi : %v %v", l, err)
	}
	// Nom inconnu (purgé) : laissé tel quel.
	casse(t, b, portee, `{"collecteur":{"sondes":[{"machine":"jamais-vu","adresse":"192.168.1.1:443"}]}}`)
	if l, err := ReparerReleves(ctx, b.db, t0); err != nil || len(l) != 0 {
		t.Errorf("inconnu : %v %v", l, err)
	}
}
