// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// Onduleur du NAS (SPEC § 332) : son état s'affiche en clair, et une autonomie
// de 14 min 50 s sur secteur n'est pas un avertissement.
func TestTableauSynologyOnduleur(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for _, x := range []struct{ etat, texte, couleur string }{
		{"OL", "Sur secteur", "ok"}, {"OL CHRG", "Sur secteur", "ok"}, {"OB DISCHRG", "Sur batterie", "erreur"},
		{"OB LB", "Batterie faible", "erreur"}, {"FSD", "Autre état", "attention"},
	} {
		db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
		if err != nil {
			t.Fatal(err)
		}
		app := db.Appender(context.Background())
		for _, s := range []struct {
			l labels.Labels
			v float64
		}{
			{labels.FromStrings("__name__", "upsInfoStatus", "job", "snmp", "instance", "nas", "upsInfoStatus", x.etat), 1},
			{labels.FromStrings("__name__", "upsBatteryRuntimeValue", "job", "snmp", "instance", "nas"), 890},
		} {
			if _, err := app.Append(0, s.l, m.UnixMilli(), s.v); err != nil {
				t.Fatal(err)
			}
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
		b.c.lecteur = alertes.NouveauLecteur(db, nil)
		b.c.cache.tout = map[string]entreeRequete{}
		vus := map[string]vueValeur{}
		tb := tableauxDepart["synology"]
		for _, r := range tb.Rangees {
			for i := range r.Panneaux {
				p := &r.Panneaux[i]
				if p.Titre != "État de l'onduleur" && p.Titre != "Autonomie" {
					continue
				}
				vp := vuePanneau{P: p}
				if err := b.c.remplirPanneau(context.Background(), &vp, valsTous(tb), time.Minute, time.Hour, m); err != nil || len(vp.Chiffres) != 1 {
					t.Fatalf("%s : %v, %d valeur(s)", p.Titre, err, len(vp.Chiffres))
				}
				vus[p.Titre] = vp.Chiffres[0]
			}
		}
		if v := vus["État de l'onduleur"]; v.Texte != x.texte || v.Couleur != x.couleur {
			t.Errorf("%s : %q (%s), %q (%s) attendu", x.etat, v.Texte, v.Couleur, x.texte, x.couleur)
		}
		if v := vus["Autonomie"]; v.Couleur != "ok" {
			t.Errorf("autonomie de 14 min 50 s : %s", v.Couleur)
		}
		db.Close()
	}
}
