// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"regexp"
	"strings"
)

// « Mirador » avec sa majuscule (SPEC § 551) : les règles déjà en base ont
// gardé les textes d'avant. Un texte réécrit par l'utilisateur ne change pas.

// notesDeMirador : début des notes écrites par le serveur (« expression
// corrigée par mirador… »).
var notesDeMirador = regexp.MustCompile(`(corrigée|élargie|ajoutée|renommée) par mirador\b`)

// textesAvantMajuscule : pour chaque texte des règles fournies qui cite
// Mirador, le texte d'avant (en minuscules) → celui d'aujourd'hui.
func textesAvantMajuscule() map[string]string {
	out := map[string]string{}
	for _, r := range ReglesMirador() {
		for _, texte := range []string{r.Resume, r.Description} {
			if strings.Contains(texte, "Mirador") {
				out[strings.ReplaceAll(texte, "Mirador", "mirador")] = texte
			}
		}
	}
	return out
}

// majusculeRegle : remet la majuscule dans les textes fournis et dans la note
// d'une règle ; vrai si la règle a changé.
func majusculeRegle(r *Regle, textes map[string]string) bool {
	change := false
	for _, champ := range []*string{&r.Resume, &r.Description} {
		if nouveau, ok := textes[*champ]; ok {
			*champ, change = nouveau, true
		}
	}
	if note := notesDeMirador.ReplaceAllString(r.Note, "$1 par Mirador"); note != r.Note {
		r.Note, change = note, true
	}
	return change
}
