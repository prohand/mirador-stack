// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"slices"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Revue du 02/01 : chaque essai échouait avant sa correction.

// N° 63 : le type demandé est choisi avant la limite.
func TestEvenementsTypeAvantLimite(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	poser := func(regle string, active, fin time.Time) {
		f := int64(0)
		if !fin.IsZero() {
			f = fin.UnixMilli()
		}
		b.executer(t, `INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin, resume) VALUES (?, '{"instance":"a"}', 'info', 'resolue', ?, ?, ?, '')`, regle, active.UnixMilli(), active.UnixMilli(), f)
	}
	for i := range 30 {
		poser("Autre", m.Add(-time.Duration(i)*time.Minute), time.Time{})
	}
	vieux := m.Add(-3 * 24 * time.Hour)
	poser("SondeEnEchec", vieux, m.Add(-time.Hour))
	for i := range 30 {
		poser("SondeLente", vieux.Add(time.Duration(i+1)*time.Minute), m.Add(-2*time.Hour))
	}
	poser("Ancienne", vieux.Add(-time.Hour), m.Add(-time.Minute))
	lire := func(max int, types ...string) (out []evenement) {
		f := filtreEvenements{Debut: m.Add(-7 * 24 * time.Hour), Fin: m, Max: max, Types: map[string]bool{}}
		for _, x := range types {
			f.Types[x] = true
		}
		return b.c.journalEvenements(t.Context(), f)
	}
	if n := len(lire(50, evSonde)); n != 31 {
		t.Errorf("sondes : %d, 31 attendues", n)
	}
	if n := len(lire(5, evSonde)); n == 0 { // 20 lignes lues au plus : avant, aucune sonde
		t.Error("aucune sonde, coupées par les autres alertes")
	}
	if l := lire(5, evResolu); len(l) == 0 || !l[0].Le.Equal(m.Add(-time.Minute).Truncate(time.Millisecond)) {
		t.Errorf("la fin la plus récente manque : %+v", l)
	}
	if l := lire(50, evAlerte); slices.ContainsFunc(l, func(e evenement) bool { return e.Type != evAlerte }) || len(l) != 31 {
		t.Errorf("alertes : %d, 31 attendues", len(l))
	}
}

// Alerte ancienne d'une règle bruyante : sa frise n'est pas vide.
func TestFriseAlerteAncienne(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	m := b.h.maintenant()
	const etq = `{"alertname":"Bruyante","instance":"web1"}`
	for i := range 260 {
		de := m.Add(-time.Duration(260-i) * time.Hour)
		b.executer(t, `INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('Bruyante', ?, 'warning', 'resolue', ?, ?, ?)`, etq, de.UnixMilli(), de.UnixMilli(), de.Add(10*time.Minute).UnixMilli())
	}
	a := alertes.Alerte{Regle: "Bruyante", Etiquettes: labels.FromStrings("alertname", "Bruyante", "instance", "web1")}
	if d := b.c.friseAlerte(t.Context(), i18n.FR, &a, m.Add(-230*time.Hour)); d.Total != 24 {
		t.Errorf("%d alertes sur la frise, 24 attendues", d.Total)
	}
}
