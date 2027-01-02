// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// Revue du 02/01 : chaque essai échouait avant sa correction.

// Disque en veille il y a 28 jours pile : sa hausse est comptée depuis sa
// dernière lecture du même jour.
func TestHausseDisqueEnVeille(t *testing.T) {
	b := nouveauBanc(t)
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m, app := b.h.maintenant(), db.Appender(t.Context())
	for _, x := range []struct {
		il time.Duration
		v  float64
	}{{28*24*time.Hour + 10*time.Hour, 2}, {0, 9}} {
		if _, err := app.Append(0, labels.FromStrings("__name__", "smartctl_device_attribute", "instance", "nas", "device", "sda", "attribute_name", smartRealloues), m.Add(-x.il).UnixMilli(), x.v); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	l := b.c.lireDisques(t.Context(), m)
	if len(l) != 1 || l[0].hausse != 7 {
		t.Errorf("%+v, hausse de 7 attendue", l)
	}
}
