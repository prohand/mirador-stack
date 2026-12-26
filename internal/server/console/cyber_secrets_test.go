// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// SPEC § 429.
func TestSecretsLogsCyber(t *testing.T) {
	b := nouveauBanc(t)
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	app, fin := db.Appender(t.Context()), b.h.maintenant()
	for _, s := range []struct {
		v    [3]float64
		etiq []string
	}{
		{[3]float64{0, 1, 3}, []string{"source", "journal", "name", "cron.service", "kind", "mots_de_passe"}},
		{[3]float64{0, 1, 1}, []string{"source", "docker", "name", "appli", "kind", "tokens"}},
		{[3]float64{5, 5, 5}, []string{"source", "journal", "name", "sudo", "kind", "mots_de_passe"}},
		{[3]float64{0, 1, 1}, []string{"source", "journal", "name", "x", "kind", "genre-inconnu"}},
	} {
		ls := labels.FromStrings(append([]string{"__name__", "mirador_logs_secrets_total", "instance", "srv1"}, s.etiq...)...)
		for i := range 60 { // 0, puis la première ligne, puis les autres
			if _, err := app.Append(0, ls, fin.Add(time.Duration(i-60)*time.Minute).UnixMilli(), s.v[min(i, 2)]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	g := b.c.secretsLogsCyber(t.Context(), fin)
	if len(g.Lignes) != 2 {
		t.Fatalf("%+v", g.Lignes)
	}
	for _, l := range g.Lignes {
		switch l.Objet {
		case "cron.service":
			if l.Raisons[0].Texte != "mot de passe" || !strings.Contains(l.Lien, "unit=cron.service") || !strings.Contains(l.Lien, "host=srv1") {
				t.Errorf("%+v", l)
			}
		case "appli":
			if l.Raisons[0].Detail != "× 1" || !strings.Contains(l.Lien, "container=appli") {
				t.Errorf("%+v", l)
			}
		default:
			t.Errorf("de trop : %+v", l)
		}
	}
}
