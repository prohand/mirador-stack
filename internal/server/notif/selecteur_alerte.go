// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"regexp"
	"slices"
	"strings"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	essais "mirador-stack/internal/sondes"
)

// Silence d'une alerte : ce qu'il vise (revue du 25/12).
//
// Avant, seules six étiquettes connues étaient reprises (machine, disque,
// conteneur…) : un silence sur une sonde, une adresse ou une tâche taisait
// toutes celles de la machine, et un silence sur une application taisait
// toutes les applications. Maintenant, toutes les étiquettes qui disent DE
// QUOI parle l'alerte sont reprises ; seules sont laissées de côté :
//   - celles qui changent d'une évaluation à l'autre pour le même problème
//     (étiquettesIgnorees) : le silence ne couvrirait plus rien ;
//   - celles qui ne font que décrire (étiquettesFaibles), sauf si l'alerte n'a
//     rien d'autre pour la reconnaître (« compte modifié » : le détail).

// etiquettesIgnorees : jamais dans un silence.
var etiquettesIgnorees = map[string]bool{
	"severity": true, "gravite": true, // la gravité peut monter pendant la panne
	"valeur": true, "value": true, "message": true, "erreur": true, "error": true,
	"version": true, "empreinte": true, "upsInfoStatus": true,
	"env": true, "collecteur": true, "via": true, // posées d'après la fiche de la machine
}

// etiquettesFaibles : reprises seulement s'il n'y a rien d'autre que la
// règle et la machine.
var etiquettesFaibles = map[string]bool{
	"job": true, "cible": true, "detail": true, "raison": true, "titre": true, "etat": true, "state": true, "status": true,
	"code": true, "duree": true, "image": true, "project": true, "restart_policy": true, "release": true, "modele": true,
	"from": true, "to": true, "alias": true, "sysname": true, "noeud": true,
}

// ordreEtiquettes : celles-ci d'abord (lisibilité) ; les autres suivent dans
// l'ordre alphabétique.
var ordreEtiquettes = []string{"instance", "host", "mountpoint", "name", "device", "mesure"}

var reEtiquetteSimple = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// SelecteurAlerte : sélecteur d'un silence qui vise cette alerte (règle,
// machine et l'objet précis), et la retrouve si elle se ferme puis revient.
func SelecteurAlerte(a *alertes.Alerte) string {
	etq := a.Etiquettes
	var noms, faibles []string
	etq.Range(func(l labels.Label) {
		switch n := l.Name; {
		case n == "alertname" || l.Value == "" || etiquettesIgnorees[n] || !reEtiquetteSimple.MatchString(n):
		case etiquettesFaibles[n] || remplacee(etq, n):
			faibles = append(faibles, n)
		default:
			noms = append(noms, n)
		}
	})
	if !slices.ContainsFunc(noms, func(n string) bool { return n != "instance" && n != "host" }) {
		// Rien de précis : ce qui décrit l'alerte sert à la reconnaître ;
		// « job » seulement en dernier recours (il ne dit que d'où vient la mesure).
		if len(faibles) > 1 {
			faibles = slices.DeleteFunc(faibles, func(n string) bool { return n == "job" })
		}
		noms = append(noms, faibles...)
	}
	place := func(n string) int {
		if i := slices.Index(ordreEtiquettes, n); i >= 0 {
			return i
		}
		return len(ordreEtiquettes)
	}
	slices.SortStableFunc(noms, func(x, y string) int { return place(x) - place(y) })
	// Adresse avec un secret (identifiants, jeton) : jamais écrite telle
	// quelle dans un silence (montré, exporté) ; voir filtreCible.
	cible := etq.Get("cible")
	masquee := cible != "" && essais.CibleSansSecret(cible) != cible
	if masquee {
		noms = slices.DeleteFunc(noms, func(n string) bool { return n == "nom" || n == "cible" })
	}
	parts := []string{`alertname="` + echapperPromQL(a.Regle) + `"`}
	taille := len(parts[0]) + 2
	ajouter := func(p string) {
		// Au-delà de la limite, le silence serait refusé : filtre laissé de côté.
		if taille += len(p) + 1; taille <= TailleMaxSelecteur {
			parts = append(parts, p)
		} else {
			taille -= len(p) + 1
		}
	}
	for _, n := range noms {
		ajouter(n + `="` + echapperPromQL(etq.Get(n)) + `"`)
	}
	if masquee && etq.Get("sonde") == "" {
		if re := filtreCible(cible); re != "" {
			ajouter(`cible=~"` + echapperPromQL(re) + `"`)
		}
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// remplacee : étiquette inutile (ou trompeuse) à côté d'une autre.
//   - ifIndex change au redémarrage d'un équipement ; ifName reste ;
//   - « site » et « groupe » d'une mesure brute (elle porte « job ») sont ceux
//     de la fiche de la machine, sauf pour le trafic web (site visité) et
//     Proxmox Backup (groupe de sauvegardes).
func remplacee(etq labels.Labels, n string) bool {
	brute := etq.Get("job") != ""
	switch n {
	case "ifIndex":
		return etq.Get("ifName") != "" || etq.Get("ifDescr") != ""
	case "site":
		return brute && etq.Get("serveur") == ""
	case "source": // webhook entrant : « cle » reconnaît l'alerte
		return etq.Get("cle") != ""
	case "groupe":
		return brute && etq.Get("datastore") == ""
	}
	return false
}

// filtreCible : expression qui reconnaît une adresse sans écrire ses
// identifiants, sa requête ni son ancre. "" si elle ne la reconnaît pas.
func filtreCible(cible string) string {
	schema, reste, _ := strings.Cut(essais.CibleSansSecret(cible), "://")
	morceaux := strings.Split(reste, "…")
	for i := range morceaux {
		morceaux[i] = regexp.QuoteMeta(morceaux[i])
	}
	re := regexp.QuoteMeta(schema) + "://(.*@)?" + strings.Join(morceaux, ".*")
	if m, err := labels.NewMatcher(labels.MatchRegexp, "cible", re); err != nil || !m.Matches(cible) {
		return ""
	}
	return re
}
