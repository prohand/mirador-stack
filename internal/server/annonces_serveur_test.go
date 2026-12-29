// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/annonces"
)

type recepteurTest struct {
	recus int
	avant func()
}

func (r *recepteurTest) Recevoir(evs []alertes.Evenement) { r.recus += len(evs); r.avant() }

// SPEC § 524 : les alertes passent d'abord à l'aiguillage, puis les pages qui
// voient la machine sont prévenues.
func TestAnnonceurAlertes(t *testing.T) {
	c := annonces.Nouveau()
	web := c.Abonner(func(m string) bool { return m == "web1" })
	bdd := c.Abonner(func(m string) bool { return m == "bdd" })
	defer c.Quitter(web)
	defer c.Quitter(bdd)
	r := &recepteurTest{}
	r.avant = func() {
		if c.Prendre(web) != 0 {
			t.Error("page prévenue avant l'aiguillage")
		}
	}
	a := annonceur{r, c}
	a.Recevoir([]alertes.Evenement{{Alerte: alertes.Alerte{Etiquettes: labels.FromStrings("instance", "web1")}}})
	if r.recus != 1 || c.Prendre(web) != annonces.Alertes || c.Prendre(bdd) != 0 {
		t.Errorf("%d reçues, ou mauvaise page prévenue", r.recus)
	}
	r.avant = func() {}
	a.Recevoir(nil)
	if c.Prendre(web) != 0 {
		t.Error("page prévenue pour rien")
	}
	annonceur{r, nil}.Recevoir([]alertes.Evenement{{}}) // sans pages : rien ne casse
}

func TestMachinesRevenues(t *testing.T) {
	var r revenues
	t0 := time.Unix(1_800_000_000, 0)
	for i, c := range []struct {
		machine int64
		a       time.Duration
		attendu bool
	}{
		{1, 0, true}, {1, 15 * time.Second, false}, {2, 20 * time.Second, true},
		{1, 5 * time.Minute, false}, {1, 11 * time.Minute, true}, {1, 11*time.Minute + time.Second, false},
	} {
		if got := r.noter(c.machine, t0.Add(c.a)); got != c.attendu {
			t.Errorf("étape %d : %v", i, got)
		}
	}
}
