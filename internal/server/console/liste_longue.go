// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "net/http"

// Listes très longues (SPEC § 625) : avec 4 000 tâches ou 3 000 conteneurs, la
// page pesait jusqu'à 13,7 Mo, et elle est relue à chaque changement. Au-delà
// de listeEntiereMax lignes, le serveur n'envoie que les lignes à problème et
// les listeMontrees premières, avec un lien « Tout afficher » (« ?tout=1 »).
// Les comptes, la recherche et les filtres du serveur portent sur toute la
// liste ; le tri, les filtres et l'impression du navigateur demandent d'abord
// la liste entière (08-table-sort.js). Un parc plus petit ne voit rien changer.

const (
	listeEntiereMax = 300 // jusque-là, tout est envoyé
	listeMontrees   = 200 // premières lignes envoyées d'une liste plus longue
)

// listeCoupee : ce qui est montré d'une liste trop longue (modèle
// « liste-coupee »). Total à 0 : liste entière.
type listeCoupee struct {
	Montrees, Total int
	Lien            string // la même page, entière
}

// Cachee : rien ne manque de ce qui est montré (les lignes laissées de côté
// seraient cachées par le filtre choisi) ; le script doit quand même le savoir.
func (l listeCoupee) Cachee() bool { return l.Montrees == l.Total }

// toutAfficher : liste entière demandée, ou page rendue par un envoi de
// formulaire (le script ne saurait pas la redemander).
func toutAfficher(q *req) bool {
	return q.r.Method != http.MethodGet || q.r.URL.Query().Get("tout") == "1"
}

// lienTout : la page, filtres gardés, avec la liste entière.
func lienTout(q *req) string {
	v := q.r.URL.Query()
	v.Set("tout", "1")
	return q.r.URL.Path + "?" + v.Encode()
}

// couperListe : les lignes à problème et les premières, dans l'ordre de la
// liste. Liste courte, ou entière demandée : rendue telle quelle.
func couperListe[T any](q *req, l []T, probleme func(T) bool) ([]T, listeCoupee) {
	if len(l) <= listeEntiereMax || toutAfficher(q) {
		return l, listeCoupee{}
	}
	out := make([]T, 0, listeMontrees)
	for i, x := range l {
		if i < listeMontrees || probleme(x) {
			out = append(out, x)
		}
	}
	if len(out) == len(l) {
		return l, listeCoupee{}
	}
	return out, listeCoupee{Montrees: len(out), Total: len(l), Lien: lienTout(q)}
}
