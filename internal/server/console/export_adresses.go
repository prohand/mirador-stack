// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"

	"mirador-stack/internal/server/modeles"
	essais "mirador-stack/internal/sondes"
)

// Adresses avec un jeton (« ?token=… ») dans l'export (SPEC § 589 et 590).
// Elles ne sont pas chiffrées en base : l'export les coupe avant le jeton,
// avec ou sans les secrets. À l'import, l'adresse coupée reprend celle d'ici.

// adresseMasquee : adresse coupée par CibleSansSecret.
var adresseMasquee = regexp.MustCompile(`(?i)https?://[^\s"]*…`)

var errAdresseMasquee = errors.New("adresse avec un secret, retiré de l'export : à saisir dans l'interface")

// rendreAdresses remet, à la place de chaque adresse masquée du fichier,
// celle d'ici qui donne la même une fois masquée. Plusieurs possibles (même
// page, jetons différents) : reprises dans l'ordre s'il y en a autant des deux
// côtés, sinon on ne devine pas. manque : adresses sans correspondance.
func rendreAdresses(fichier, ici []string) (rendues []string, manque []bool) {
	masque := func(s string) bool { return adresseMasquee.MatchString(s) && !slices.Contains(ici, s) }
	possibles, demandes, rang := map[string][]string{}, map[string]int{}, map[string]int{}
	for _, s := range ici {
		if m := essais.TexteSansSecret(s); m != s {
			possibles[m] = append(possibles[m], s)
		}
	}
	for _, s := range fichier {
		if masque(s) {
			demandes[s]++
		}
	}
	rendues, manque = slices.Clone(fichier), make([]bool, len(fichier))
	for i, s := range fichier {
		if !masque(s) {
			continue
		}
		p := possibles[s]
		switch {
		case len(p) > 0 && len(slices.Compact(slices.Clone(p))) == 1:
			rendues[i] = p[0]
		case len(p) > 0 && len(p) == demandes[s]:
			rendues[i] = p[rang[s]]
			rang[s]++
		default:
			manque[i] = true
		}
	}
	return rendues, manque
}

// textes appelle f sur chaque texte d'un document JSON décodé, toujours dans
// le même ordre, et le remplace par sa réponse.
func textes(v any, f func(string) string) any {
	switch x := v.(type) {
	case string:
		return f(x)
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			x[k] = textes(x[k], f)
		}
	case []any:
		for i := range x {
			x[i] = textes(x[i], f)
		}
	}
	return v
}

// masquerAdressesConfig : configuration d'agents prête pour l'export.
func masquerAdressesConfig(doc any) { textes(doc, essais.TexteSansSecret) }

// reprendreAdresses : configuration d'agents lue dans un fichier, avec les
// adresses d'ici. Erreur si une adresse n'a pas de correspondance : la
// configuration n'est alors pas changée.
func reprendreAdresses(doc, actuel any) error {
	liste := func(v any) (l []string) {
		textes(v, func(s string) string { l = append(l, s); return s })
		return l
	}
	rendues, manque := rendreAdresses(liste(doc), liste(actuel))
	if slices.Contains(manque, true) {
		return errAdresseMasquee
	}
	i := -1
	textes(doc, func(string) string { i++; return rendues[i] })
	return nil
}

// lireModeleExporte : modèle personnel lu dans un fichier. Ses adresses
// coupées reprennent celles du modèle du même nom, s'il est déjà ici.
func lireModeleExporte(brut []byte) (*modeles.Modele, error) {
	m, err := modeles.DecoderModele(brut)
	if err != nil || !adresseMasquee.Match(brut) {
		return m, err
	}
	var doc, ici any
	if err := json.Unmarshal(brut, &doc); err != nil {
		return nil, err
	}
	if ancien := modeles.Trouver(m.Nom); ancien != nil && ancien.Perso {
		b, err := json.Marshal(ancien)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &ici); err != nil {
			return nil, err
		}
	}
	if err := reprendreAdresses(doc, ici); err != nil {
		return nil, err
	}
	if brut, err = json.Marshal(doc); err != nil {
		return nil, err
	}
	return modeles.DecoderModele(brut)
}
