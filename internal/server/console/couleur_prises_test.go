// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Retour du 27/12 (SPEC § 459) : toutes les alertes prises en charge, et les
// machines restaient orange dans « Le parc d'un coup d'œil ».
func TestCouleurSansPrises(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "critique", "mixte", "prise", "saine")
	num := int64(0)
	al := func(m, g string, prise bool) resumeAlerte {
		num++
		return resumeAlerte{ID: num, Regle: "CpuEleve", Machine: m, Gravite: g, Etat: "active", Acquittee: prise}
	}
	q := &req{t: b.h.maintenant(), l: i18n.FR, r: httptest.NewRequest("GET", "/", nil)}
	parc := b.c.parc(q, []resumeAlerte{
		al("prise", "info", true), al("prise", "warning", true),
		al("mixte", "warning", true), al("mixte", "warning", false),
		al("critique", "critical", true),
	})
	attendu := map[string]ligneParc{
		"prise":    {ClasseEtat: "ok", Etat: "En ligne", Prises: 2},
		"mixte":    {ClasseEtat: "attention", Etat: "Avertissement", Alertes: 1, Prises: 1, AlerteID: 4},
		"critique": {ClasseEtat: "erreur", Etat: "Critique", Alertes: 1, AlerteID: 5},
		"saine":    {ClasseEtat: "ok", Etat: "En ligne"},
	}
	if len(parc) != len(attendu) {
		t.Fatalf("%d machines", len(parc))
	}
	for _, l := range parc {
		a := attendu[l.Nom]
		if l.ClasseEtat != a.ClasseEtat || l.Etat != a.Etat || l.Alertes != a.Alertes || l.Prises != a.Prises {
			t.Errorf("%s : %s %s, %d alertes, %d prises", l.Nom, l.ClasseEtat, l.Etat, l.Alertes, l.Prises)
		}
		// Page Machines : l'alerte est nommée, avec son lien (SPEC § 546).
		if l.AlerteID != a.AlerteID || (l.AlerteNom != "") != (a.AlerteID != 0) || l.AlerteNom == "CpuEleve" {
			t.Errorf("%s : alerte %d %q", l.Nom, l.AlerteID, l.AlerteNom)
		}
	}
	// Page Machines : point vert, pastille grise en dernier.
	v := vueMachine{}
	v.Nom, v.VuLe = "prise", 1
	m := &ligneParc{Prises: 2}
	if p := pointMachine(v, m); p != "ok" {
		t.Errorf("point : %s", p)
	}
	tu := tuileMachine{vueMachine: v, M: m}
	if !slices.Equal(tu.Pastilles(), []string{"prises"}) {
		t.Errorf("pastilles : %v", tu.Pastilles())
	}
	var s strings.Builder
	page, err := b.c.pages.page("machines")
	if err != nil {
		t.Fatal(err)
	}
	if err := page.ExecuteTemplate(&s, "pastille-tuile", map[string]any{"T": tu, "K": "prises"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.String(), `title="2 alertes prises en charge">2 prises en charge</a>`) || strings.Contains(s.String(), "attention") {
		t.Errorf("pastille : %s", s.String())
	}
}

// Schéma réseau : même règle, d'après les alertes du moteur.
func TestSchemaSansPrises(t *testing.T) {
	al := func(id int64, m, g string) alertes.Alerte {
		return alertes.Alerte{ID: id, Etiquettes: labels.FromStrings("instance", m), Gravite: g, Etat: "active"}
	}
	liste := []alertes.Alerte{al(1, "a", "warning"), al(2, "b", "warning"), al(3, "b", "warning"), al(4, "c", "critical")}
	e := etatsDe(sansPrises(liste, map[int64]infoPrise{1: {}, 2: {}, 4: {}}))
	if e.machines["a"] != 0 || e.nb["a"] != 0 || e.machines["b"] != 1 || e.nb["b"] != 1 || e.machines["c"] != 2 {
		t.Errorf("%v %v", e.machines, e.nb)
	}
}
