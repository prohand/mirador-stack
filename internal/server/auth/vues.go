// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"context"
	"database/sql"
	"errors"
)

// Vues retenues par le compte (SPEC § 182, revue de l'interface du 10/12) :
// la période des fiches machine et des tableaux, l'onglet de la vue
// d'ensemble (Résumé / Ruche), la vue des conteneurs (Par projet /
// Liste) et celle de la page Alertes (par machine, règle, site, liste). Avant : gardées par le navigateur (localStorage) et appliquées par
// une redirection après le chargement, donc la page était construite deux
// fois. Maintenant le serveur applique la vue retenue dès la première
// requête. Simple préférence d'affichage, comme le thème : pas d'audit,
// permise au rôle lecture et aux comptes limités.
//
// Coût : quatre petites colonnes texte dans la table utilisateurs, lues avec
// le compte (déjà en cache 10 s) ; une écriture seulement quand le choix
// change.

// Choix de vue que l'on peut retenir.
const (
	VuePeriode    = "periode"        // 1h, 6h, 24h, 7d, 30d
	VueAccueil    = "vue_accueil"    // resume, ruche
	VueConteneurs = "vue_conteneurs" // projet, liste
	VueAlertes    = "vue_alertes"    // machine, regle, site, liste
)

// vuesPermises : valeurs acceptées pour chaque choix. Liste fermée : rien
// d'autre n'est écrit en base.
var vuesPermises = map[string]map[string]bool{
	VuePeriode:    {"1h": true, "6h": true, "24h": true, "7d": true, "30d": true},
	VueAccueil:    {"resume": true, "ruche": true},
	VueConteneurs: {"projet": true, "liste": true},
	VueAlertes:    {"machine": true, "regle": true, "site": true, "liste": true},
}

// VuePermise : valeur acceptée pour ce choix de vue.
func VuePermise(quoi, valeur string) bool { return vuesPermises[quoi][valeur] }

// requetesVue : requête d'écriture de chaque choix (noms de colonnes écrits
// ici, jamais tirés de la requête HTTP). siVide : seulement si rien n'est
// encore retenu (reprise des anciens choix du navigateur).
var requetesVue = map[string][2]string{
	VuePeriode: {`UPDATE utilisateurs SET periode = ? WHERE id = ?`,
		`UPDATE utilisateurs SET periode = ? WHERE id = ? AND periode = ''`},
	VueAccueil: {`UPDATE utilisateurs SET vue_accueil = ? WHERE id = ?`,
		`UPDATE utilisateurs SET vue_accueil = ? WHERE id = ? AND vue_accueil = ''`},
	VueConteneurs: {`UPDATE utilisateurs SET vue_conteneurs = ? WHERE id = ?`,
		`UPDATE utilisateurs SET vue_conteneurs = ? WHERE id = ? AND vue_conteneurs = ''`},
	VueAlertes: {`UPDATE utilisateurs SET vue_alertes = ? WHERE id = ?`,
		`UPDATE utilisateurs SET vue_alertes = ? WHERE id = ? AND vue_alertes = ''`},
}

// ErrVueInconnue : choix ou valeur hors de la liste permise.
var ErrVueInconnue = errors.New("vue inconnue")

// DefinirVue : retient un choix de vue pour ce compte.
func DefinirVue(ctx context.Context, db *sql.DB, id int64, quoi, valeur string) error {
	return definirVue(ctx, db, id, quoi, valeur, false)
}

// DefinirVueSiVide : retient un choix seulement si le compte n'en a pas
// encore (reprise d'un ancien choix gardé par le navigateur : il n'écrase
// pas un choix fait depuis un autre appareil).
func DefinirVueSiVide(ctx context.Context, db *sql.DB, id int64, quoi, valeur string) error {
	return definirVue(ctx, db, id, quoi, valeur, true)
}

func definirVue(ctx context.Context, db *sql.DB, id int64, quoi, valeur string, siVide bool) error {
	r, ok := requetesVue[quoi]
	if !ok || !VuePermise(quoi, valeur) {
		return ErrVueInconnue
	}
	q := r[0]
	if siVide {
		q = r[1]
	}
	_, err := db.ExecContext(ctx, q, valeur, id)
	return err
}

// VueDe : choix retenu par ce compte (vide = aucun).
func VueDe(u Utilisateur, quoi string) string {
	switch quoi {
	case VuePeriode:
		return u.Periode
	case VueAccueil:
		return u.VueAccueil
	case VueConteneurs:
		return u.VueConteneurs
	case VueAlertes:
		return u.VueAlertes
	}
	return ""
}
