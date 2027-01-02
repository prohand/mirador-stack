// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"net/url"
	"strings"
	"testing"
)

// Apparences au choix (SPEC § 253) : choix par compte dans « Mon compte »,
// attribut data-apparence sur la page, valeur inconnue refusée, règles CSS
// présentes pour chaque apparence.
func TestApparences(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	_, page, _ := b.get(adm, "/account")
	if strings.Contains(page, "data-apparence") || !strings.Contains(page, `id="apparence"`) {
		t.Fatal("par défaut : apparence classique (pas de data-apparence), et le choix dans Mon compte")
	}
	for _, a := range []string{"ardoise", "sobre", "boreal", "terminal", "prune", "encre", "leazone", "editorial"} {
		if !strings.Contains(page, `name="apparence" value="`+a+`"`) {
			t.Errorf("choix %q absent de Mon compte", a)
		}
		b.post(adm, "/account/appearance", url.Values{"csrf": {b.csrf(adm, "/account")}, "apparence": {a}})
		if _, p, _ := b.get(adm, "/"); !strings.Contains(p, `data-apparence="`+a+`"`) {
			t.Errorf("apparence %q choisie : data-apparence absent", a)
		}
	}
	// Valeur inconnue : refusée, le choix précédent reste.
	if code, _, _ := b.post(adm, "/account/appearance", url.Values{"csrf": {b.csrf(adm, "/account")}, "apparence": {`x" onload="y`}}); code != 400 {
		t.Errorf("apparence inconnue : code %d, 400 attendu", code)
	}
	if _, p, _ := b.get(adm, "/"); !strings.Contains(p, `data-apparence="editorial"`) {
		t.Error("après un refus, l'apparence précédente doit rester")
	}
	// Retour à Classique.
	b.post(adm, "/account/appearance", url.Values{"csrf": {b.csrf(adm, "/account")}, "apparence": {""}})
	if _, p, _ := b.get(adm, "/"); strings.Contains(p, "data-apparence") {
		t.Error("retour à Classique : data-apparence encore là")
	}
	css, _ := fs.ReadFile(fichiers, "statique/mirador.css")
	for _, r := range []string{
		`:root[data-apparence="ardoise"] .kpi.kpi-erreur`, `:root[data-apparence="ardoise"] .puce.bleu`,
		`:root[data-apparence="sobre"] .kpis, :root[data-apparence="sobre"] .cases-etat`,
		`:root[data-apparence="editorial"] h1 { font-family: var(--app-serif)`,
		`:root[data-apparence="boreal"] .jauge.ok i`, `:root[data-apparence="terminal"] h1::before`,
		`:root[data-apparence="prune"] .nav-bas`, `:root[data-apparence="encre"] .nav-bas a.actif`,
		`:root[data-apparence="leazone"] body { font-family: "Atkinson Next"`,
		`fieldset.choix-apparence`,
	} {
		if !strings.Contains(string(css), r) {
			t.Errorf("règle CSS %q absente", r)
		}
	}
}
