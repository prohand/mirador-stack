// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"slices"
	"strings"
	"testing"

	"mirador-stack/internal/server/modeles"
)

// Onduleur réseau (SPEC § 437) : chaque règle du modèle sonne pour ce qu'elle
// dit, et rien ne sonne pour un onduleur en bonne santé.
func TestReglesOnduleurReseau(t *testing.T) {
	m := modeles.Trouver("onduleur")
	if m == nil || !m.Auto {
		t.Fatal("modèle absent")
	}
	sain := map[string]float64{"source": 3, "batterie_etat": 2, "batterie_pct": 100, "autonomie_secondes": 2400, "charge_pct": 30, "watts": 300}
	cas := map[string]struct {
		change map[string]float64
		veut   []string
	}{
		"sain":     {nil, nil},
		"coupure":  {map[string]float64{"source": 5, "autonomie_secondes": 120}, []string{"OnduleurReseauSurBatterie"}},
		"vide":     {map[string]float64{"source": 5, "batterie_etat": 3}, []string{"OnduleurReseauBatterieFaible", "OnduleurReseauSurBatterie"}},
		"use":      {map[string]float64{"autonomie_secondes": 200, "alarme": 1}, []string{"OnduleurReseauAlarme", "OnduleurReseauAutonomieCourte"}},
		"charge":   {map[string]float64{"charge_pct": 92}, []string{"OnduleurReseauSurcharge"}},
		"detourne": {map[string]float64{"source": 4}, []string{"OnduleurReseauSansProtection"}},
	}
	var noms []string
	for nom := range cas {
		noms = append(noms, nom)
	}
	slices.Sort(noms)
	b, serie := bancMesures(t, noms...)
	for nom, x := range cas {
		vals := map[string]float64{}
		for _, l := range []map[string]float64{sain, x.change} {
			for k, v := range l {
				vals[k] = v
			}
		}
		for k, v := range vals {
			etq := []string{"__name__", "mirador_onduleur_" + k, "instance", nom, "job", "snmp"}
			if k == "alarme" {
				etq = append(etq, "alarme", "batterie à changer")
			}
			serie(v, etq...)
		}
	}
	sonne := map[string][]string{}
	for _, r := range m.Regles {
		expr := strings.NewReplacer("$charge_pct", "85", "$autonomie_min", "5").Replace(r.Expr)
		ech, err := b.c.instant(t.Context(), expr, b.h.maintenant())
		if err != nil {
			t.Fatalf("%s : %v", r.Nom, err)
		}
		for _, e := range ech {
			sonne[e.Etiquettes.Get("instance")] = append(sonne[e.Etiquettes.Get("instance")], r.Nom)
		}
	}
	for nom, x := range cas {
		slices.Sort(sonne[nom])
		if !slices.Equal(sonne[nom], x.veut) {
			t.Errorf("%s : %v, %v attendu", nom, sonne[nom], x.veut)
		}
	}
	// Sa page montre ses courbes, et il compte dans la consommation.
	if tb, v, nom := b.c.tableauEquipement(t.Context(), "sain", b.h.maintenant()); tb != "onduleur" || v != "onduleur" || nom != "sain" {
		t.Errorf("tableau : %s %s %s", tb, v, nom)
	}
	n := 0
	for _, s := range b.c.lireEnergie(t.Context(), reglageEnergie{}, b.h.maintenant()) {
		if s.Machine == "sain" && s.Onduleur && s.Watts == 300 && s.Charge == 30 {
			n++
		}
	}
	if n != 1 {
		t.Error("onduleur absent de la consommation")
	}
}
