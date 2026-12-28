// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"net/url"
	"slices"
	"strings"

	"mirador-stack/internal/server/messagerie"
)

// Quarantaine : recherche, domaine et tri (SPEC § 478). Faits par le serveur :
// une ligne pas montrée n'est pas dans le formulaire, « Tout cocher » ne peut
// donc pas l'emporter.

type quarantaineMail struct {
	Texte, Domaine, Tri string
	Domaines            []string // des destinataires
	Lignes              []messagerie.EnQuarantaine
}

// Filtre : une partie seulement est montrée.
func (x quarantaineMail) Filtre() bool { return x.Texte != "" || x.Domaine != "" }

// trisQuarantaine : le premier est celui d'office.
var trisQuarantaine = []choixApres{{Cle: "", Texte: "les plus récents"}, {Cle: "score", Texte: "score le plus haut"}, {Cle: "score-bas", Texte: "score le plus bas"}}

// Tris proposés, avec celui choisi.
func (x quarantaineMail) Tris() (out []choixApres) {
	for _, t := range trisQuarantaine {
		t.Choisi = t.Cle == x.Tri
		out = append(out, t)
	}
	return out
}

// quarantaineDe lit les filtres (adresse de la page, ou formulaire d'une
// action). l est déjà rangée, la plus récente d'abord.
func quarantaineDe(v url.Values, l []messagerie.EnQuarantaine) (x quarantaineMail) {
	x.Texte = couperTexte(strings.TrimSpace(v.Get("q")))
	x.Domaine = strings.ToLower(couperTexte(strings.TrimSpace(v.Get("domaine"))))
	if t := v.Get("tri"); slices.ContainsFunc(trisQuarantaine, func(c choixApres) bool { return c.Cle == t }) {
		x.Tri = t
	}
	cherche := strings.ToLower(x.Texte)
	for _, m := range l {
		d := domaineDe(m.Dest)
		if d != "" && !slices.Contains(x.Domaines, d) {
			x.Domaines = append(x.Domaines, d)
		}
		if x.Domaine != "" && d != x.Domaine {
			continue
		}
		if cherche != "" && !slices.ContainsFunc([]string{m.Expediteur, m.Dest, m.Sujet, m.Qid}, func(s string) bool { return strings.Contains(strings.ToLower(s), cherche) }) {
			continue
		}
		x.Lignes = append(x.Lignes, m)
	}
	slices.Sort(x.Domaines)
	if x.Domaine != "" && !slices.Contains(x.Domaines, x.Domaine) { // vidé depuis : le choix reste lisible
		x.Domaines = append(x.Domaines, x.Domaine)
	}
	switch x.Tri {
	case "score":
		slices.SortStableFunc(x.Lignes, func(a, b messagerie.EnQuarantaine) int { return cmp.Compare(b.Score, a.Score) })
	case "score-bas":
		slices.SortStableFunc(x.Lignes, func(a, b messagerie.EnQuarantaine) int { return cmp.Compare(a.Score, b.Score) })
	}
	return x
}

// lien : la même vue, après une action.
func (x quarantaineMail) lien(d donneesMail) string {
	v := d.valeurs()
	v.Set("vue", "quarantaine")
	for k, y := range map[string]string{"q": x.Texte, "domaine": x.Domaine, "tri": x.Tri} {
		if y != "" {
			v.Set(k, y)
		}
	}
	return avecValeurs(cheminMail, v)
}
