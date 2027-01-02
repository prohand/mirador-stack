// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Contrastes (demande du 20/12, SPEC § 248.6) : chaque couleur de texte du
// thème, posée sur le fond où elle sert, atteint 4,5:1 (WCAG 2, niveau AA
// pour le texte courant), en clair comme en sombre. Les deux blocs du thème
// sombre (choix du système et choix forcé) restent identiques.

var reVariableCouleur = regexp.MustCompile(`--([\w-]+):\s*(#[0-9A-Fa-f]{6})\b`)

// blocCSS : variables de couleur du premier bloc qui suit sel.
func blocCSS(t *testing.T, css, sel string) map[string]string {
	t.Helper()
	i := strings.Index(css, sel)
	if i < 0 {
		t.Fatalf("bloc %q absent de mirador.css", sel)
	}
	j := strings.Index(css[i:], "{") + i
	k := strings.Index(css[j:], "}") + j
	out := map[string]string{}
	for _, m := range reVariableCouleur.FindAllStringSubmatch(css[j:k], -1) {
		out[m[1]] = strings.ToUpper(m[2])
	}
	return out
}

// luminance relative (WCAG 2).
func luminance(hex string) float64 {
	var c [3]float64
	for i := range c {
		v, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		x := float64(v) / 255
		if x <= 0.03928 {
			c[i] = x / 12.92
		} else {
			c[i] = math.Pow((x+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

func rapportContraste(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}

// melange : couleur c à p (0 à 1) sur le fond bg (color-mix en srgb).
func melange(c, bg string, p float64) string {
	var out [3]uint64
	for i := range out {
		x, _ := strconv.ParseUint(c[1+2*i:3+2*i], 16, 8)
		y, _ := strconv.ParseUint(bg[1+2*i:3+2*i], 16, 8)
		out[i] = uint64(math.Round(float64(x)*p + float64(y)*(1-p)))
	}
	return "#" + strings.ToUpper(strconv.FormatUint(out[0]<<16|out[1]<<8|out[2]|1<<24, 16)[1:])
}

func TestContrastesTheme(t *testing.T) {
	b, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	clair := blocCSS(t, css, ":root {")
	sombreSysteme := blocCSS(t, css, `:root:not([data-theme="clair"]) {`)
	sombre := blocCSS(t, css, `:root[data-theme="sombre"] {`)
	for k, v := range sombre {
		if sombreSysteme[k] != v {
			t.Errorf("thème sombre : --%s vaut %s (choix forcé) et %s (choix du système)", k, v, sombreSysteme[k])
		}
	}
	complet := map[string]string{}
	for k, v := range clair {
		complet[k] = v
	}
	for k, v := range sombre {
		complet[k] = v
	}
	for _, th := range []struct {
		nom string
		v   map[string]string
	}{{"clair", clair}, {"sombre", complet}} {
		verifierContrastes(t, th.nom, th.v)
	}
}

// pairesContraste : texte / fond où il est posé.
var pairesContraste = [][2]string{
	{"texte", "fond"}, {"texte", "carte"}, {"texte", "champ"}, {"doux", "carte"}, {"doux", "fond"},
	{"pale", "carte"}, {"pale", "fond"}, {"pale", "survol"}, {"pale", "entete-table"},
	{"accent-texte", "carte"}, {"accent-texte", "fond"}, {"accent-texte", "accent-fond"},
	{"ok", "ok-fond"}, {"ok", "carte"}, {"attention", "attention-fond"}, {"attention", "carte"},
	{"erreur", "erreur-fond"}, {"erreur", "carte"}, {"info", "info-fond"}, {"info", "carte"},
	{"ombre-texte", "ombre-fond"}, {"sur-accent", "accent"}, {"sur-erreur", "erreur"},
	{"menu-texte", "menu"}, {"menu-doux", "menu"}, {"menu-pale", "menu"}, {"menu-doux", "menu-actif"},
}

// verifierContrastes : chaque paire de pairesContraste atteint 4,5:1 avec
// les couleurs v (thème complet : variables de base puis surcharges).
func verifierContrastes(t *testing.T, nom string, v map[string]string) {
	t.Helper()
	for _, p := range pairesContraste {
		a, b := v[p[0]], v[p[1]]
		if a == "" || b == "" {
			t.Errorf("%s : --%s ou --%s absente", nom, p[0], p[1])
			continue
		}
		if r := rapportContraste(a, b); r < 4.5 {
			t.Errorf("%s : --%s (%s) sur --%s (%s) : %.2f:1, 4,5:1 au moins", nom, p[0], a, p[1], b, r)
		}
	}
	// Bord des champs de saisie : 3:1 (WCAG 2, éléments d'interface ; § 291),
	// aussi sur les fonds gris et colorés où un champ peut se trouver (§ 292).
	for _, fond := range []string{"carte", "fond", "champ", "survol", "entete-table", "accent-fond"} {
		if r := rapportContraste(v["bord-saisie"], v[fond]); r < 3 {
			t.Errorf("%s : --bord-saisie (%s) sur --%s (%s) : %.2f:1, 3:1 au moins", nom, v["bord-saisie"], fond, v[fond], r)
		}
	}
	// Couleurs d'appoint sur leur fond teinté à 15 % (catégories d'audit,
	// types de sonde).
	for _, c := range []string{"c-rose", "c-violet", "c-sarcelle"} {
		fond := melange(v[c], v["carte"], 0.15)
		if r := rapportContraste(v[c], fond); r < 4.5 {
			t.Errorf("%s : --%s (%s) sur son fond teinté (%s) : %.2f:1", nom, c, v[c], fond, r)
		}
	}
}

// fusion : copie de a, puis les variables des blocs suivants par-dessus.
func fusion(blocs ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, b := range blocs {
		for k, v := range b {
			out[k] = v
		}
	}
	return out
}

// Apparences au choix (SPEC § 253) : chacune atteint les mêmes contrastes
// que l'apparence classique, en jour comme en nuit ; ses deux blocs de nuit
// (choix du système, choix forcé) sont identiques.
func TestContrastesApparences(t *testing.T) {
	b, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	clair := blocCSS(t, css, ":root {")
	sombre := fusion(clair, blocCSS(t, css, `:root[data-theme="sombre"] {`))
	for _, a := range []string{"ardoise", "sobre", "editorial", "boreal", "terminal", "prune", "encre", "leazone"} {
		sel := `:root[data-apparence="` + a + `"]`
		jour := blocCSS(t, css, sel+" {")
		nuitSysteme := blocCSS(t, css, sel+`:not([data-theme="clair"]) {`)
		nuit := blocCSS(t, css, sel+`[data-theme="sombre"] {`)
		if len(nuit) == 0 {
			t.Errorf("%s : bloc de nuit vide", a)
		}
		for k, v := range nuit {
			if nuitSysteme[k] != v {
				t.Errorf("%s : --%s vaut %s (nuit forcée) et %s (nuit du système)", a, k, v, nuitSysteme[k])
			}
		}
		verifierContrastes(t, a+" jour", fusion(clair, jour))
		verifierContrastes(t, a+" nuit", fusion(sombre, jour, nuit))
	}
}

// Formes en plus des couleurs (SPEC § 248.6) : choix par compte, attribut
// data-formes sur la page, règles CSS présentes.
func TestFormesCouleurs(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	if _, page, _ := b.get(adm, "/account"); strings.Contains(page, "data-formes") || !strings.Contains(page, `id="formes"`) {
		t.Fatal("par défaut : pas de data-formes, mais le choix dans Mon compte")
	}
	b.post(adm, "/account/shapes", url.Values{"csrf": {b.csrf(adm, "/account")}, "formes": {"1"}})
	if _, page, _ := b.get(adm, "/"); !strings.Contains(page, "data-formes") {
		t.Error("formes choisies : data-formes absent")
	}
	b.post(adm, "/account/shapes", url.Values{"csrf": {b.csrf(adm, "/account")}})
	if _, page, _ := b.get(adm, "/"); strings.Contains(page, "data-formes") {
		t.Error("formes retirées : data-formes encore là")
	}
	css, _ := fs.ReadFile(fichiers, "statique/mirador.css")
	for _, r := range []string{`html[data-formes] .pastille.ok::before`, `html[data-formes] .pastille.erreur::before`, `html[data-formes] .frise-barres rect.g-warning`} {
		if !strings.Contains(string(css), r) {
			t.Errorf("règle CSS %q absente", r)
		}
	}
}
