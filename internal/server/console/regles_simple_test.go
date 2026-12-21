// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
)

// « À regarder » (SPEC § 268) : seules les règles en alerte ou en erreur
// restent dans le tableau du groupe, les autres sont mises à part, dans
// l'ordre.
func TestSeparerCalmes(t *testing.T) {
	ls := []ligneRegle{
		{R: alertes.Regle{Nom: "A"}},
		{R: alertes.Regle{Nom: "B"}, Sante: alertes.SanteRegle{EnAlerte: 2}},
		{R: alertes.Regle{Nom: "C"}, Sante: alertes.SanteRegle{Erreur: "expression invalide"}},
		{R: alertes.Regle{Nom: "D"}},
	}
	vues, calmes := separerCalmes(ls)
	if len(vues) != 2 || vues[0].R.Nom != "B" || vues[1].R.Nom != "C" {
		t.Errorf("à regarder : %+v", vues)
	}
	if len(calmes) != 2 || calmes[0].R.Nom != "A" || calmes[1].R.Nom != "D" {
		t.Errorf("calmes : %+v", calmes)
	}
}

// Page Règles : filtres en boutons avec leur nombre, menu « ⋯ » par règle
// (plus de boutons Désactiver / Exclure sur chaque ligne), nom technique
// en info-bulle, pas de pastille « Modèle … » dans le groupe du modèle.
func TestPageReglesSimple(t *testing.T) {
	b := nouveauBanc(t)
	rs := []alertes.Regle{
		{Nom: "LinuxCpuEleve", Groupe: "modele_linux", Origine: "modele:linux", Expr: `cpu > 90`, Gravite: "warning", Active: true},
		{Nom: "DisqueTest", Groupe: "disques", Expr: `disque > 90`, Gravite: "warning", Active: true},
	}
	if _, err := alertes.Enregistrer(t.Context(), b.c.db, rs, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/rules")
	for _, attendu := range []string{
		`class="segment filtre-regles"`, `href="/rules?f=alerte"`, `En alerte <b>`, `Désactivées <b>`,
		`<details class="menu-action menu-carte">`, `Exclure des machines…`, `title="LinuxCpuEleve"`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	for _, absent := range []string{`<select name="f"`, `class="bouton secondaire petit" href="/rules/except/`, `<small class="doux">LinuxCpuEleve</small>`, `>Modèle Linux</a>`} {
		if strings.Contains(corps, absent) {
			t.Errorf("page : %q encore là", absent)
		}
	}
	// Recherche : le filtre choisi est gardé, le lien « Toutes » garde la recherche.
	_, corps, _ = b.get(c, "/rules?f=desactivees&q=linux")
	if !strings.Contains(corps, `<input type="hidden" name="f" value="desactivees">`) || !strings.Contains(corps, `href="/rules?q=linux"`) {
		t.Error("filtre ou recherche perdus")
	}
}
