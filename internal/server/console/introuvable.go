// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "net/http"

// introuvable : page 404 normale, avec le menu et des liens de retour (SPEC
// § 573). Avant : « 404 page not found », en anglais, sur une page blanche.
// Un script (panneau, liste en direct) reçoit une ligne de texte : il ouvre
// ensuite la page entière, ou garde ce qu'il montrait.
func (c *Console) introuvable(q *req, titre, menu, texte string, liens ...lienAide) {
	if q.r.Header.Get("X-Requested-With") == "mirador" {
		q.w.Header().Set("Cache-Control", "no-store")
		http.Error(q.w, q.T(titre), http.StatusNotFound)
		return
	}
	if texte == "" {
		c.rendreCode(q, http.StatusNotFound, "introuvable", titre, menu, nil)
		return
	}
	for i := range liens {
		liens[i].Texte = q.T(liens[i].Texte)
	}
	c.rendreCode(q, http.StatusNotFound, "introuvable", titre, menu, &aideIntrouvable{Texte: q.T(texte), Liens: liens})
}

// fonctionAbsente : fonction pas activée sur ce serveur.
func (c *Console) fonctionAbsente(q *req, menu string) {
	c.introuvable(q, "Page introuvable", menu, "Cette fonction n'est pas activée, ou l'adresse est fausse.")
}
