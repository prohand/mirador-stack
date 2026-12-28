// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"strings"
)

// Fichiers servis sans leurs commentaires (SPEC § 451). La feuille de style
// et les scripts sont très commentés pour rester simples à maintenir : un
// tiers de leur poids. Le navigateur n'en a pas besoin. Ils sont retirés une
// fois, au démarrage ; les fichiers du dépôt ne changent pas.
//
// Pas un « minifieur » : seulement les commentaires, les lignes vides et les
// espaces de début de ligne. Le code servi reste lisible, ligne par ligne.

// aAlleger : nos fichiers, écrits à la main. Ceux d'une bibliothèque
// (uPlot) n'y sont pas : leur licence est dans leurs commentaires.
var aAlleger = map[string]bool{
	"mirador.css": true, "mirador.js": true, "graphes.js": true,
	"attaques-direct.js": true, "ecran-mural.js": true, "passkey.js": true, "push.js": true, "recharge-page.js": true,
}

// licenceServie : gardée en tête de chaque fichier allégé.
const licenceServie = "/* SPDX-License-Identifier: GPL-3.0-or-later. Source commentée : github.com/prohand/mirador-stack */\n"

// alleger : contenu à servir pour ce fichier (inchangé s'il n'est pas dans
// la liste ou si l'on n'est pas sûr de pouvoir le faire).
func alleger(nom string, b []byte) []byte {
	if !aAlleger[nom] {
		return b
	}
	var court []byte
	var ok bool
	if strings.HasSuffix(nom, ".css") {
		court, ok = allegerCSS(b)
	} else {
		court, ok = allegerJS(b)
	}
	if !ok {
		return b
	}
	return append([]byte(licenceServie), court...)
}

// allegerCSS retire les commentaires, sauf dans un texte entre guillemets.
// Faux si un commentaire ou un texte n'est pas fermé.
func allegerCSS(b []byte) ([]byte, bool) {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		switch {
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			fin := bytes.Index(b[i+2:], []byte("*/"))
			if fin < 0 {
				return nil, false
			}
			i += 2 + fin + 2
			out = append(out, ' ') // « a/**/b » reste deux mots
		case b[i] == '"' || b[i] == '\'':
			j := i + 1
			for j < len(b) && b[j] != b[i] {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(b) {
				return nil, false
			}
			out = append(out, b[i:j+1]...)
			i = j + 1
		default:
			out = append(out, b[i])
			i++
		}
	}
	return lignesUtiles(out, false), true
}

// allegerJS retire les lignes qui ne sont qu'un commentaire « // ». Un
// commentaire en bout de ligne reste : il faudrait comprendre le script
// (textes, expressions régulières) pour le couper sans risque. Faux si le
// script a des textes sur plusieurs lignes (« ` », ou « \ » en fin de ligne),
// où une telle ligne pourrait être du texte.
func allegerJS(b []byte) ([]byte, bool) {
	if bytes.IndexByte(b, '`') >= 0 || bytes.Contains(b, []byte("\\\n")) || bytes.Contains(b, []byte("\\\r")) {
		return nil, false
	}
	return lignesUtiles(b, true), true
}

// repereJS : début de chaque partie de mirador.js, gardé pour retrouver le
// fichier du dépôt depuis le navigateur (SPEC § 213).
var repereJS = []byte("// ===== js/")

// lignesUtiles : sans les lignes vides ni les espaces autour de chaque ligne.
func lignesUtiles(b []byte, sansCommentaires bool) []byte {
	out := make([]byte, 0, len(b))
	for ligne := range bytes.Lines(b) {
		ligne = bytes.TrimSpace(ligne)
		if len(ligne) == 0 || (sansCommentaires && bytes.HasPrefix(ligne, []byte("//")) && !bytes.HasPrefix(ligne, repereJS)) {
			continue
		}
		out = append(append(out, ligne...), '\n')
	}
	return out
}
