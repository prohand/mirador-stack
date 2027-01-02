// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"testing"
	"time"
)

// L'heure du serveur a été fausse : une sauvegarde est datée de l'année
// prochaine. Celle du jour est faite quand même, et l'alerte « sauvegarde
// trop ancienne » ne se tait pas (SPEC § 625).
func TestSauvegardeDateeDuFutur(t *testing.T) {
	src := preparer(t)
	m := time.Date(2026, 11, 10, 0, 5, 0, 0, time.UTC)
	p := planificateurTest(t, src, &m)
	r := ReglagesDefaut()
	r.Heure, r.Fuseau = "23:50", "UTC"
	if err := EcrireReglages(ctx, src.DB, r, "test", m.AddDate(0, 0, -5)); err != nil {
		t.Fatal(err)
	}
	poser := func(t1 time.Time) {
		t.Helper()
		if _, err := src.DB.Exec(`INSERT INTO sauvegardes(demandee_le, origine, statut, fin) VALUES (?, 'planifiee', 'ok', ?)`, t1.Unix(), t1.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	compter := func() (n int) {
		_ = src.DB.QueryRow(`SELECT count(*) FROM sauvegardes`).Scan(&n)
		return n
	}
	poser(time.Date(2026, 11, 8, 23, 50, 0, 0, time.UTC))
	futur := time.Now().AddDate(1, 0, 0)
	poser(futur)
	if err := p.Tour(ctx); err != nil || compter() != 3 {
		t.Errorf("veille manquée : %d lignes, %v", compter(), err)
	}
	m = time.Date(2026, 11, 10, 23, 51, 0, 0, time.UTC)
	if err := p.Tour(ctx); err != nil || compter() != 4 {
		t.Errorf("sauvegarde du jour : %d lignes, %v", compter(), err)
	}
	if e, ok, err := DerniereReussie(ctx, src.DB); err != nil || !ok || e.Fin >= futur.Unix() {
		t.Errorf("dernière réussie : %+v %v %v", e, ok, err)
	}
}
