// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/base"
)

// Vus : jours différents, dernière heure et total des 24 h, par pare-feu.
func TestVus(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	fin := time.Unix(1_800_000_000, 0)
	h := fin
	m, err := Nouveau(ctx, Options{DB: db, Maintenant: func() time.Time { return h }})
	if err != nil {
		t.Fatal(err)
	}
	recevoir := func(pf string, ilYA time.Duration, n int) {
		h = fin.Add(-ilYA)
		m.Recevoir(pf, protocole.FluxBloque{Sens: "entrant", IP: netip.MustParseAddr("203.0.113.5"), Port: 22, Proto: "tcp", N: n}, h)
		m.Ecrire(ctx, true)
	}
	recevoir("vieux", 9*24*time.Hour, 5) // hors des 7 jours
	recevoir("arrete", 5*24*time.Hour, 1)
	recevoir("arrete", 4*24*time.Hour, 1)
	recevoir("arrete", 3*24*time.Hour, 1)
	recevoir("actif", 2*24*time.Hour, 7)
	recevoir("actif", 2*time.Hour, 3)
	recevoir("actif", time.Minute, 4)
	v, err := m.Vus(ctx, fin)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 2 || v["arrete"].Jours != 3 || v["arrete"].N24h != 0 || v["actif"].Jours != 2 || v["actif"].N24h != 7 ||
		fin.Sub(v["actif"].Derniere) > time.Hour {
		t.Errorf("%+v", v)
	}
	// Sans base : rien, sans erreur.
	sans, _ := Nouveau(ctx, Options{})
	if v, err := sans.Vus(ctx, fin); err != nil || len(v) != 0 {
		t.Errorf("sans base : %+v %v", v, err)
	}
}
