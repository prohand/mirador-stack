// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// Ce qu'un vrai navigateur subit dans une page restée ouverte (SPEC § 625).
// Le reste est essayé par la CI (.github/navigateurs/essai.js).

// Animation sans fin : « opacity » et « transform » seulement. Une ombre, un
// rayon ou une largeur font repeindre la page à chaque image, tant que
// l'onglet est ouvert.
func TestAnimationsSansFin(t *testing.T) {
	css := string(regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAll(statiques["/static/mirador.css"].brut, nil))
	etapes := map[string]string{}
	for _, m := range regexp.MustCompile(`@keyframes\s+([\w-]+)\s*\{((?:[^{}]*\{[^{}]*\})*)`).FindAllStringSubmatch(css, -1) {
		etapes[m[1]] = m[2]
	}
	vues := regexp.MustCompile(`animation:\s*([\w-]+)[^;}]*\binfinite\b`).FindAllStringSubmatch(css, -1)
	if len(vues) < 3 {
		t.Fatalf("%d animation(s) sans fin lue(s) : la recherche ne marche plus", len(vues))
	}
	for _, v := range vues {
		props := regexp.MustCompile(`([\w-]+)\s*:`).FindAllStringSubmatch(etapes[v[1]], -1)
		if len(props) == 0 {
			t.Errorf("%s : étapes de l'animation introuvables", v[1])
		}
		for _, p := range props {
			if p[1] != "opacity" && p[1] != "transform" {
				t.Errorf("%s : anime « %s » sans fin", v[1], p[1])
			}
		}
	}
}

// Préchargement : les liens des blocs remplacés sans cesse n'en sont pas (le
// navigateur garderait en mémoire chaque ancien bloc).
func TestPrechargementSansBlocsEnDirect(t *testing.T) {
	var doc struct {
		Prefetch []struct {
			Where struct {
				Selecteur string `json:"selector_matches"`
			} `json:"where"`
		} `json:"prefetch"`
	}
	if err := json.Unmarshal(statiques["/static/"+fichierPrecharge].brut, &doc); err != nil || len(doc.Prefetch) != 1 {
		t.Fatalf("règles illisibles : %v", err)
	}
	for _, bloc := range []string{"[data-vivant]", "[data-rafraichir]", "[data-recharger]", "[data-flux-fil]", "[data-rq-lignes]", "[data-twd]", "[data-bpd]", "[data-logs-table]", "[data-ad]"} {
		if !strings.Contains(doc.Prefetch[0].Where.Selecteur, bloc) {
			t.Errorf("liens de %s préchargés", bloc)
		}
	}
}

// Page de statut : style et script ont leur empreinte dans l'adresse ; les
// anciennes adresses, sans empreinte ou dépassées, répondent toujours.
func TestAdressesPageDeStatut(t *testing.T) {
	b := nouveauBanc(t)
	c := b.client()
	for chemin, cache := range map[string]string{
		"/status.css":                       "public, max-age=3600",
		"/status.css?v=ancienne":            "public, max-age=3600",
		"/status.css?v=" + verStyleStatut:   "public, max-age=31536000, immutable",
		"/status.js":                        "public, max-age=3600",
		"/status.js?v=" + verScriptStatut(): "public, max-age=31536000, immutable",
	} {
		if code, _, h := b.get(c, chemin); code != http.StatusOK || h.Get("Cache-Control") != cache {
			t.Errorf("%s : %d, %q", chemin, code, h.Get("Cache-Control"))
		}
	}
}
