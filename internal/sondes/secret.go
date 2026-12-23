// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Adresses montrées sans secret (SPEC § 304). Une adresse http(s) peut
// porter un secret à deux endroits :
//   - les identifiants : « https://compte:motdepasse@hote/ » ;
//   - la requête ou l'ancre : « https://hote/etat?token=… ».
//
// Les retirer se fait ici, et seulement ici : pages, messages, historique
// des envois et journal d'audit passent tous par ces fonctions. Le moteur
// d'alertes et les séries gardent l'adresse complète (c'est elle qui dit de
// quelle sonde il s'agit).

// CibleSansSecret : l'adresse sans identifiants, requête ni ancre. « … »
// signale ce qui a été coupé. Ce qui n'est pas une adresse « schéma:// »
// (hôte:port, chemin de fichier…) est rendu tel quel.
//
// Un mot de passe tapé sans être encodé peut contenir « / », « ? », « # » ou
// « @ » : on ne sait alors plus où il s'arrête. Dans ce doute, on montre
// moins : seulement ce qui suit le dernier « @ », ou rien.
//
// Une adresse sans identifiants garde ses « @ » (« https://hote/@equipe »).
func CibleSansSecret(cible string) string {
	i := strings.Index(cible, "://")
	if i < 0 {
		return cible
	}
	schema, reste := cible[:i+3], cible[i+3:]
	fin := strings.IndexAny(reste, `/?#\`)
	if fin < 0 {
		fin = len(reste)
	}
	hote, suite := reste[:fin], reste[fin:]
	identifiants := false
	if k := strings.LastIndexByte(hote, '@'); k >= 0 {
		hote, identifiants = hote[k+1:], true
	}
	coupe := strings.IndexAny(suite, "?#")
	portFaux := !portValable(hote)
	if arobase := strings.LastIndexByte(suite, '@'); arobase >= 0 && (identifiants || portFaux) {
		// Le mot de passe continue peut-être jusqu'à ce « @ ».
		if coupe >= 0 && coupe < arobase {
			return schema + "…"
		}
		if coupe >= 0 {
			return schema + "…" + suite[arobase+1:coupe] + "…"
		}
		return schema + "…" + suite[arobase+1:]
	}
	if portFaux { // « compte:motdepasse… » coupé avant son « @ »
		return schema + "…"
	}
	if coupe >= 0 {
		suite = suite[:coupe] + "…"
	}
	return schema + hote + suite
}

// portValable : « hote », « hote:443 », « [::1]:443 ». Faux si ce qui suit
// « : » n'est pas un port (donc sans doute un mot de passe).
func portValable(hote string) bool {
	if strings.HasPrefix(hote, "[") {
		k := strings.IndexByte(hote, ']')
		if k < 0 {
			return false
		}
		hote = hote[k+1:]
	}
	_, port, avec := strings.Cut(hote, ":")
	if !avec || port == "" {
		return true
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

// reAdresse : une adresse http(s) au milieu d'un texte.
var reAdresse = regexp.MustCompile(`(?i)https?://\S+`)

// TexteSansSecret : un texte libre (ancien résumé d'alerte, message déjà
// envoyé) dont chaque adresse passe par CibleSansSecret.
func TexteSansSecret(texte string) string {
	if !strings.Contains(texte, "://") {
		return texte
	}
	return reAdresse.ReplaceAllStringFunc(texte, func(a string) string {
		// Balise de message qui suit l'adresse (« </i> », « ">Voir ») et
		// ponctuation de la phrase : pas dans l'adresse.
		fin := len(a)
		for _, balise := range []string{"</", `">`} {
			if k := strings.Index(a[:fin], balise); k >= 0 {
				fin = k
			}
		}
		fin = len(strings.TrimRight(a[:fin], `).,;:!»"'`))
		propre := CibleSansSecret(a[:fin])
		if propre == a[:fin] {
			return a
		}
		return propre + a[fin:]
	})
}

// JSONSansSecret : un document JSON (ou plusieurs à la suite) dont chaque
// texte passe par TexteSansSecret. Le reste du document n'est pas touché
// (ordre des clés, espaces). Illisible : traité comme un texte.
func JSONSansSecret(doc string) string {
	if !strings.Contains(doc, "://") && !strings.Contains(doc, `:\/`) {
		return doc
	}
	var b strings.Builder
	dec := json.NewDecoder(strings.NewReader(doc))
	ecrit := 0
	for {
		avant := int(dec.InputOffset())
		jeton, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return TexteSansSecret(doc)
		}
		s, ok := jeton.(string)
		if !ok {
			continue
		}
		propre := TexteSansSecret(s)
		if propre == s {
			continue
		}
		// Le texte lu commence à son guillemet (après « , », « : », espaces).
		debut := avant + strings.IndexByte(doc[avant:], '"')
		b.WriteString(doc[ecrit:debut])
		b.WriteString(texteJSON(propre))
		ecrit = int(dec.InputOffset())
	}
	b.WriteString(doc[ecrit:])
	return b.String()
}

// texteJSON : texte entre guillemets, « & » et « < » lisibles.
func texteJSON(s string) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s) // un texte s'écrit toujours
	return strings.TrimSuffix(b.String(), "\n")
}
