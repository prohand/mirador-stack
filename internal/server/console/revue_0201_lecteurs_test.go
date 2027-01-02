// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

// Revue du 02/01 : chaque essai échouait avant sa correction.

// N° 55 : première lecture ratée après un redémarrage.
func TestLecteursGardesSiLectureRatee(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := context.Background(), b.h.maintenant()
	ip := netip.MustParseAddr("203.0.113.5")
	for i := range 10 {
		b.c.noterLecture(ctx, "vps1", ip, 100, 3, m.Add(time.Duration(i)*15*time.Minute))
	}
	m = m.Add(3 * time.Hour)
	b.c.lecteursBlocage = lecteursBlocage{} // redémarrage
	b.executer(t, `ALTER TABLE reglages RENAME TO reglages_x`)
	b.c.lecteursVus(ctx, nil, m)
	b.c.noterLecture(ctx, "vps1", ip, 7, 3, m)
	b.c.noterLecture(ctx, "vps2", ip, 0, 3, m)
	b.executer(t, `ALTER TABLE reglages_x RENAME TO reglages`)
	b.c.noterLecture(ctx, "vps3", ip, 0, 3, m)
	b.c.lecteursBlocage = lecteursBlocage{} // et encore
	l := b.c.lecteursVus(ctx, nil, m)
	if len(l) != 3 {
		t.Fatalf("%d lecteurs, 3 attendus : %+v", len(l), l)
	}
	for _, x := range l {
		if x.Nom == "vps1" && (x.Essai || x.Paquets != 1007 || x.Le != m.Unix()) {
			t.Errorf("vps1 : %+v", x)
		}
	}
	// Page quittée pendant la lecture : la liste est lue quand même.
	b.c.lecteursBlocage = lecteursBlocage{}
	annule, fin := context.WithCancel(ctx)
	fin()
	if n := len(b.c.lecteursVus(annule, nil, m)); n != 3 {
		t.Errorf("page quittée : %d lecteurs", n)
	}
}
