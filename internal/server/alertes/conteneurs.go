// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import "regexp"

// État d'un conteneur Docker (SPEC § 464). L'agent met l'état dans une
// étiquette de la mesure (state="exited", puis state="running") : à chaque
// changement, une nouvelle série commence, et l'ancienne reste lisible 5 min.
// Un conteneur relancé restait donc « arrêté » 5 min, et un conteneur arrêté
// restait « en marche ». L'état le plus récent est le bon.

const mesureConteneur = "node_docker_container_running"

// plusRecent : conteneurs dont le dernier état « a » est plus récent que « b ».
func plusRecent(a, b string) string {
	heure := func(etat string) string {
		return "max by (instance, name) (timestamp(" + mesureConteneur + "{" + etat + "}))"
	}
	return "(" + heure(a) + " > " + heure(b) + ")"
}

const (
	etatMarche = `state="running"`
	etatArret  = `state!="running"`
)

// ExprConteneurArrete : conteneurs arrêtés. filtre : étiquettes, sans accolades.
func ExprConteneurArrete(filtre string) string {
	return mesureConteneur + "{" + filtre + "} == 0 unless on (instance, name) " + plusRecent(etatMarche, etatArret)
}

// ExprConteneurs : tous les conteneurs (1 en marche, 0 arrêté), une fois
// chacun. filtre : étiquettes, sans accolades, "" pour tous.
func ExprConteneurs(filtre string) string {
	if filtre != "" {
		filtre = ", " + filtre
	}
	return "(" + mesureConteneur + "{" + etatMarche + filtre + "} unless on (instance, name) " + plusRecent(etatArret, etatMarche) +
		" or " + mesureConteneur + "{" + etatArret + filtre + "} unless on (instance, name) " + plusRecent(etatMarche, etatArret) + ")"
}

// reConteneurArrete : la règle d'avant, avec ses filtres (règle reprise de
// vmalert ou créée par l'assistant).
var reConteneurArrete = regexp.MustCompile(`^` + mesureConteneur + `\{([^{}]*)\} == 0$`)

const noteConteneurArrete = "expression corrigée par Mirador (retour du 27/12) : un conteneur relancé n'est plus vu arrêté pendant 5 min"
