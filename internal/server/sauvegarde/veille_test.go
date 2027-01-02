// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"testing"
	"time"
)

// Sauvegarde réglée à 23:50, serveur arrêté de 23:49 à 00:05 : elle est faite
// au retour, une seule fois (SPEC § 625).
func TestVeilleManquee(t *testing.T) {
	src := preparer(t)
	a := func(j, h, mn int) time.Time { return time.Date(2026, 11, j, h, mn, 0, 0, time.UTC) }
	m := a(9, 23, 40)
	p := planificateurTest(t, src, &m)
	r := ReglagesDefaut()
	r.Heure, r.Fuseau = "23:50", "UTC"
	if err := EcrireReglages(ctx, src.DB, r, "test", m); err != nil {
		t.Fatal(err)
	}
	verifier := func(le time.Time, attendu int, quoi string) {
		t.Helper()
		m = le
		if err := p.Tour(ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		if _ = src.DB.QueryRow(`SELECT count(*) FROM sauvegardes`).Scan(&n); n != attendu {
			t.Errorf("%s : %d sauvegardes, %d attendues", quoi, n, attendu)
		}
	}
	verifier(a(10, 0, 5), 0, "jamais de sauvegarde avant : rien à rattraper")
	verifier(a(10, 23, 50), 1, "à l'heure")
	verifier(a(12, 0, 5), 2, "celle du 11 a été manquée")
	verifier(a(12, 0, 6), 2, "rattrapée une seule fois")
	verifier(a(12, 23, 50), 3, "celle du 12, à l'heure")
	m = a(14, 0, 1)
	if err := EcrireReglages(ctx, src.DB, r, "test", m); err != nil { // heure changée : pas de rattrapage
		t.Fatal(err)
	}
	verifier(a(14, 0, 5), 3, "réglages changés depuis")
}
