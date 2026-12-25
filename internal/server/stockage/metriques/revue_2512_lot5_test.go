// SPDX-License-Identifier: GPL-3.0-or-later

package metriques

import (
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// N° 38 : points bruts partis avant la fin de leur conservation (plafond de
// taille) : le début de la période vient des agrégats, sans trou.
func TestRevue2512BrutPartiAvant(t *testing.T) {
	h := nouvelleHorloge(t0)
	m := ouvrir(t, t.TempDir(), h)
	defer m.Fermer()
	for i := 0; i < 5*24*6; i++ {
		d := time.Duration(i) * 10 * time.Minute
		h.regler(t0.Add(d))
		if err := m.Ecrire(ctx, []stockage.Serie{serie("cpu_usage_user", "fw", pt(d, 5))}); err != nil {
			t.Fatal(err)
		}
		if i%36 == 0 {
			if err := m.Agreger(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	lire := func(debut time.Time) (n int, trou time.Duration, agrege bool) {
		t.Helper()
		fin := h.maintenant()
		q, agrege, err := m.Interroger(debut.UnixMilli(), fin.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		defer q.Close()
		ss, err := lireTout(ctx, q, toutLir, nom("cpu_usage_user"))
		if err != nil || len(ss) != 1 {
			t.Fatalf("%d séries, %v", len(ss), err)
		}
		avant := debut.UnixMilli()
		for _, p := range ss[0].Points {
			if n > 0 && p.T <= avant {
				t.Fatalf("points en désordre ou en double")
			}
			trou = max(trou, time.Duration(p.T-avant)*time.Millisecond)
			avant = p.T
			n++
		}
		return n, max(trou, time.Duration(fin.UnixMilli()-avant)*time.Millisecond), agrege
	}
	debut := t0.Add(time.Hour)
	// Tout est là : base brute seule, comme avant.
	if _, trou, agrege := lire(debut); agrege || trou > 20*time.Minute {
		t.Fatalf("brut complet : agrégé %v, trou de %s", agrege, trou)
	}
	// Le plafond de taille a retiré les vieux blocs, pas la conservation.
	if err := m.brut.Compact(ctx); err != nil {
		t.Fatal(err)
	}
	r := m.Reglages()
	normal := r.RetentionBrut
	r.RetentionBrut = 48 * time.Hour
	if err := m.Regler(r); err != nil {
		t.Fatal(err)
	}
	for limite := time.Now().Add(10 * time.Second); plusTot(m).Before(t0.Add(24*time.Hour)) && time.Now().Before(limite); {
		time.Sleep(50 * time.Millisecond)
	}
	r.RetentionBrut = normal
	if err := m.Regler(r); err != nil {
		t.Fatal(err)
	}
	if plusTot(m).Before(t0.Add(24 * time.Hour)) {
		t.Fatal("blocs bruts encore là")
	}
	if _, trou, _ := lire(debut); trou > 20*time.Minute {
		t.Errorf("trou de %s dans la courbe", trou)
	}
	// Période récente : base brute seule.
	if _, _, agrege := lire(h.maintenant().Add(-time.Hour)); agrege {
		t.Error("dernière heure lue dans les agrégats")
	}
}

func plusTot(m *Moteur) time.Time {
	if bs := m.brut.Blocks(); len(bs) > 0 {
		return time.UnixMilli(bs[0].Meta().MinTime)
	}
	return time.UnixMilli(m.brut.Head().MinTime())
}
