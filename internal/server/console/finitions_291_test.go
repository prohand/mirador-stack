// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// TestFinitions291 : finitions de toutes les apparences (SPEC § 291).
func TestFinitions291(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(brut)
	for _, r := range []string{
		`:root[data-apparence="sobre"] .kpis.en-puces { gap: 6px; background: none;`, // pas de bande grise
		`.barres-jours i { width: 7px; height: 22px; border-radius: 2px; background: var(--ok); }`,
		`border: 1px solid var(--bord-saisie)`,
		`.ecm-grille:has(> :nth-child(4):last-child)`,
		`@media (min-width: 641px) and (max-width: 1399px) {`,
	} {
		if !strings.Contains(css, r) {
			t.Errorf("règle absente : %s", r)
		}
	}
	for _, r := range []string{`background: #22C55E`, `background: #EF4444`} {
		if strings.Contains(css, r) {
			t.Errorf("couleur fixe de retour : %s", r)
		}
	}
}

// TestTexteComposant : l'état d'un composant s'accorde avec son nombre.
func TestTexteComposant(t *testing.T) {
	for _, c := range []struct {
		l         i18n.Langue
		brut, att string
	}{
		{i18n.FR, "1 avertissement(s)", "1 avertissement"},
		{i18n.FR, "2 avertissement(s)", "2 avertissements"},
		{i18n.FR, "3 alerte(s) critique(s)", "3 alertes critiques"},
		{i18n.EN, "1 avertissement(s)", "1 warning"},
		{i18n.EN, "2 avertissement(s)", "2 warnings"},
		{i18n.FR, "OK", "OK"},
	} {
		if r := texteComposant(c.l, c.brut); r != c.att {
			t.Errorf("%s %q : %q, attendu %q", c.l, c.brut, r, c.att)
		}
	}
}
