// SPDX-License-Identifier: GPL-3.0-or-later

package taches

import (
	"testing"
	"time"
)

func heureParis(t *testing.T, s string) time.Time {
	t.Helper()
	l, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	d, err := time.ParseInLocation("2006-01-02 15:04:05", s, l)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Revue du 25/12, n° 66 : une tâche quotidienne à heure fixe revient après
// 25 h la nuit du passage à l'heure d'hiver : fausse alerte « en retard ».
func TestEcheanceChangementHeure(t *testing.T) {
	ancien := Fuseau
	defer func() { Fuseau = ancien }()
	paris := heureParis(t, "2026-01-01 00:00:00").Location()
	h := func(s string) time.Time { return heureParis(t, s) }
	utc := func(s string) time.Time {
		d, err := time.Parse(time.DateTime, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	const jour = 24 * time.Hour
	for _, c := range []struct {
		nom     string
		fuseau  *time.Location
		periode time.Duration
		fin     time.Time
		veut    time.Time // échéance, marge d'une heure
	}{
		{"jour ordinaire", paris, jour, h("2026-10-10 03:30:04"), h("2026-10-11 04:30:04")},
		{"heure d'hiver", paris, jour, h("2026-10-24 03:30:04"), h("2026-10-25 04:30:04")},
		{"heure d'hiver, le lendemain", paris, jour, h("2026-10-25 03:30:04"), h("2026-10-26 04:30:04")},
		{"heure d'hiver, veille au soir", paris, jour, h("2026-10-24 23:00:00"), h("2026-10-26 00:00:00")},
		{"heure d'hiver, chaque semaine", paris, 7 * jour, h("2026-10-20 03:30:00"), h("2026-10-27 04:30:00")},
		{"heure d'hiver, toutes les 6 h", paris, 6 * time.Hour, h("2026-10-25 00:00:10"), h("2026-10-25 07:00:10")},
		// 2 h 30 revient deux fois : la seconde (1 h 30 UTC) est acceptée.
		{"heure d'hiver, heure double", paris, jour, h("2026-10-24 02:30:00"), utc("2026-10-25 02:30:00")},
		{"toutes les heures", paris, time.Hour, utc("2026-10-25 00:10:00"), utc("2026-10-25 02:10:00")},
		// Heure d'été : pas plus tôt que 24 h (machine en UTC), pas plus tard.
		{"heure d'été", paris, jour, h("2026-03-28 03:30:00"), h("2026-03-29 05:30:00")},
		{"heure d'été, le lendemain", paris, jour, h("2026-03-29 03:30:00"), h("2026-03-30 04:30:00")},
		{"interface en UTC", time.UTC, jour, h("2026-10-24 03:30:04"), utc("2026-10-25 02:30:04")},
	} {
		Fuseau = func() *time.Location { return c.fuseau }
		ta := Tache{Periode: c.periode, Marge: time.Hour, CreeLe: c.fin}
		if e := Echeance(ta, Releve{Fin: c.fin}); !e.Equal(c.veut) {
			t.Errorf("%s : %s, attendu %s", c.nom, e.In(paris), c.veut.In(paris))
		}
		if e := Echeance(ta, Releve{}); !e.Equal(c.veut) { // jamais vue
			t.Errorf("%s, jamais vue : %s", c.nom, e.In(paris))
		}
	}
	// Le cas de la revue : 16 s de plus que 25 h.
	Fuseau = func() *time.Location { return paris }
	ta := Tache{Periode: jour, Marge: time.Hour}
	if e := Calculer(ta, Releve{Fin: h("2026-10-24 03:30:04")}, h("2026-10-25 03:30:20")); e.Probleme {
		t.Errorf("fausse alerte : %s", e.Texte)
	}
}
