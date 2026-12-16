// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
)

// Page d'une alerte (SPEC § 224.10) : actions sous le titre, étiquettes en
// clair (brutes repliées), pas de « 0 / 0 / 0 » ni de courbe pour une
// règle oui/non, mais une frise des 24 h.
func TestPageAlerte224(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	regles := []alertes.Regle{
		{Nom: "MachineEteinte", Groupe: "test", Expr: `up == 0`, Gravite: "critical", Active: true},
		{Nom: "DisqueTest", Groupe: "test", Expr: `node_filesystem_avail_bytes < 1`, Gravite: "warning", Active: true},
	}
	if _, err := alertes.Enregistrer(t.Context(), b.c.db, regles, "test", m); err != nil {
		t.Fatal(err)
	}
	inserer := func(regle string) string {
		res, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, 'critical', 'active', ?, ?)`,
			regle, `{"alertname":"`+regle+`","instance":"sup","severity":"critical"}`, m.UnixMilli(), m.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return "/alerts/" + strconv.FormatInt(id, 10)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, inserer("MachineEteinte"))
	for _, attendu := range []string{`<div class="actions actions-tete-alerte">`, `<th title="instance">Machine</th>`,
		`<details class="etiquettes-brutes">`, `<th>alertname</th>`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("alerte oui/non : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "Valeur au début / max / dernière") {
		t.Error("alerte oui/non : valeurs 0 / 0 / 0 affichées")
	}
	if b.c.lecteur != nil && !strings.Contains(corps, "En alerte sur 24 h") {
		t.Error("alerte oui/non : frise absente")
	}
	// Les actions du haut viennent avant le tableau « État ».
	if i, j := strings.Index(corps, "actions-tete-alerte"), strings.Index(corps, "<h2>État</h2>"); i < 0 || j < 0 || i > j {
		t.Error("actions pas sous le titre")
	}
	_, corps, _ = b.get(c, inserer("DisqueTest"))
	if !strings.Contains(corps, "Valeur au début / max / dernière") {
		t.Error("alerte à seuil : valeur absente")
	}
	if strings.Contains(corps, "En alerte sur 24 h") {
		t.Error("alerte à seuil : frise au lieu de la courbe")
	}
}
