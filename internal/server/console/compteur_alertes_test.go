// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Retour du 12/12 (SPEC § 208) : le compteur « Alertes » du menu était
// toujours rouge, même pour une seule info. Il prend la couleur de la plus
// grave : rouge (critique), orange (avertissement), bleu (info).
func TestCompteurAlertesCouleur(t *testing.T) {
	al := func(machine, gravite, etat string) alertes.Alerte {
		return alertes.Alerte{Etiquettes: labels.FromStrings("instance", machine), Gravite: gravite, Etat: etat}
	}
	alID := func(id int64, machine, gravite string) alertes.Alerte {
		a := al(machine, gravite, "active")
		a.ID = id
		return a
	}
	tous := func(string) bool { return true }
	cas := []struct {
		nom    string
		as     []alertes.Alerte
		voit   func(string) bool
		prises map[int64]infoPrise
		n      int
		classe string
	}{
		{"aucune", nil, tous, nil, 0, ""},
		{"info seule", []alertes.Alerte{al("unifi", "info", "active")}, tous, nil, 1, "info"},
		{"info et avertissement", []alertes.Alerte{al("a", "info", "active"), al("b", "warning", "active")}, tous, nil, 2, "attention"},
		{"critique d'abord", []alertes.Alerte{al("a", "critical", "active"), al("b", "info", "active")}, tous, nil, 2, ""},
		{"critique ensuite", []alertes.Alerte{al("a", "info", "active"), al("b", "warning", "active"), al("c", "critical", "active")}, tous, nil, 3, ""},
		{"critique en attente : pas comptée", []alertes.Alerte{al("a", "critical", "en_attente"), al("b", "info", "active")}, tous, nil, 1, "info"},
		{"critique hors périmètre : pas comptée", []alertes.Alerte{al("paris", "critical", "active"), al("lyon", "info", "active")},
			func(m string) bool { return m == "lyon" }, nil, 1, "info"},
		// Retour du 13/12 (SPEC § 218) : une alerte prise en charge ne
		// compte plus, ni pour le nombre ni pour la couleur.
		{"critique prise en charge : pas comptée", []alertes.Alerte{alID(1, "a", "critical"), alID(2, "b", "info")}, tous,
			map[int64]infoPrise{1: {Par: "admin", Le: 1}}, 1, "info"},
		{"toutes prises en charge : zéro", []alertes.Alerte{alID(1, "a", "critical")}, tous,
			map[int64]infoPrise{1: {Par: "admin", Le: 1}}, 0, ""},
	}
	for _, c := range cas {
		n, classe := compteurAlertes(c.as, c.voit, c.prises, func(*alertes.Alerte) string { return "" })
		if n != c.n || classe != c.classe {
			t.Errorf("%s : %d %q, attendu %d %q", c.nom, n, classe, c.n, c.classe)
		}
	}
	// Le menu reprend la couleur.
	p := &Page{NbAlertes: 1, ClasseAlertes: "info"}
	if l := p.lienDe(entreeMenu{Cle: "alertes", Href: "/alerts", Libelle: "Alertes"}); l.Compteur != 1 || l.ClasseCompteur != "info" {
		t.Errorf("menu : %d %q", l.Compteur, l.ClasseCompteur)
	}
}
