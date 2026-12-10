// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"

	"mirador-stack/internal/server/auth"
)

// Vues retenues par le compte (SPEC § 182, revue de l'interface du 10/12) :
// période des fiches machine et des tableaux, onglet Résumé / Ruche de la
// vue d'ensemble, vue Par projet / Liste des conteneurs, vue de la page
// Alertes (par machine, règle, site, liste).
//
// Avant : le navigateur gardait le choix (localStorage) et, après le
// chargement, rechargeait la page avec « ?periode= » ou « ?vue= » : le
// serveur construisait la page deux fois (et /logs pouvait partir sur 30
// jours). Maintenant :
//   - un paramètre explicite dans l'adresse l'emporte toujours, et il est
//     retenu dans le compte (une écriture seulement s'il change) ;
//   - sans paramètre, le serveur applique tout de suite le choix retenu.
//
// /logs n'en tient pas compte : il garde sa période par défaut (courte),
// la période retenue ne vaut que pour les fiches machine et les tableaux.
// Simple préférence d'affichage, comme le thème : permise au rôle lecture
// et aux comptes limités, pas d'audit.

// vueRetenue : valeur à appliquer pour ce choix. explicite : valeur donnée
// par l'adresse (« » = aucune). Une valeur explicite permise est retenue
// dans le compte ; une valeur explicite inconnue est rendue telle quelle
// (la page la refuse ou prend son défaut, comme avant).
func (c *Console) vueRetenue(q *req, quoi, explicite string) string {
	if explicite == "" {
		return auth.VueDe(q.u, quoi)
	}
	if auth.VuePermise(quoi, explicite) && auth.VueDe(q.u, quoi) != explicite {
		if err := auth.DefinirVue(q.r.Context(), c.db, q.u.ID, quoi, explicite); err == nil {
			q.u = majVue(q.u, quoi, explicite)
			c.oublierComptes()
		} else if c.journal != nil {
			c.journal.Warn("console : vue non retenue", "utilisateur", q.u.Nom, "erreur", err)
		}
	}
	return explicite
}

// majVue : copie du compte avec le nouveau choix (même requête).
func majVue(u auth.Utilisateur, quoi, v string) auth.Utilisateur {
	switch quoi {
	case auth.VuePeriode:
		u.Periode = v
	case auth.VueAccueil:
		u.VueAccueil = v
	case auth.VueConteneurs:
		u.VueConteneurs = v
	case auth.VueAlertes:
		u.VueAlertes = v
	}
	return u
}

// periodeRetenue : paramètres d'une fiche machine ou d'un tableau, avec la
// période retenue par le compte quand l'adresse n'en donne pas. Un zoom
// (« de » et « a ») sans période garde la période par défaut de la page,
// comme avant.
func (c *Console) periodeRetenue(q *req) url.Values {
	v := q.r.URL.Query()
	p := v.Get("periode")
	if p == "" && v.Get("de") != "" {
		return v
	}
	if p = c.vueRetenue(q, auth.VuePeriode, p); p != "" {
		v.Set("periode", p)
	}
	return v
}

// postVues : reprise, une seule fois, des anciens choix gardés par le
// navigateur (mirador.js les envoie puis les efface). Ne remplace pas un
// choix déjà retenu dans le compte (fait depuis un autre appareil). Valeurs
// inconnues ignorées : 204 quand même, pour que le navigateur les efface.
func (c *Console) postVues(q *req) {
	ok := false
	for champ, quoi := range map[string]string{"periode": auth.VuePeriode, "accueil": auth.VueAccueil, "conteneurs": auth.VueConteneurs} {
		if v := q.r.PostFormValue(champ); auth.VuePermise(quoi, v) {
			if err := auth.DefinirVueSiVide(q.r.Context(), c.db, q.u.ID, quoi, v); err != nil {
				http.Error(q.w, q.T("erreur interne"), http.StatusInternalServerError)
				return
			}
			ok = true
		}
	}
	if ok {
		c.oublierComptes()
	}
	q.w.WriteHeader(http.StatusNoContent)
}
