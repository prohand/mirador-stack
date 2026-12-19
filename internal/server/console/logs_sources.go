// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"slices"
)

// Sources des logs (SPEC § 247) : le journal système des machines, les
// conteneurs Docker et le syslog des équipements réseau (collecteur). La
// page les sépare d'un clic (onglets) et chaque ligne porte sa source.

// sourcesConnues : job des lignes → libellé et classe de la pastille, dans
// l'ordre des onglets.
var sourcesConnues = []struct{ Job, Titre, Classe string }{
	{"journal", "Système", "src-systeme"},
	{"docker", "Docker", "src-docker"},
	{"syslog", "Équipements", "src-syslog"},
}

// sourceLog : libellé (non traduit) et classe de la pastille d'une ligne.
// Une source inconnue garde son nom brut, sans couleur.
func sourceLog(job string) (titre, classe string) {
	for _, s := range sourcesConnues {
		if s.Job == job {
			return s.Titre, s.Classe
		}
	}
	return job, "src-autre"
}

// origineLog : d'où vient la ligne, en clair : unité systemd, sinon
// conteneur, sinon programme (ident : noyau, sshd hors unité, programme
// d'un équipement en syslog). Avant le § 247, une ligne sans unité ni
// conteneur n'affichait que « journal » ou « syslog ».
func origineLog(champs map[string]string) string {
	for _, k := range []string{"unit", "container", "ident"} {
		if v := champs[k]; v != "" {
			return v
		}
	}
	return ""
}

// ongletSource : un onglet « Tout · Système · Docker · Équipements ».
type ongletSource struct {
	Titre, Classe, Lien string
	Actif               bool
}

// ongletsSources : « Tout », Système et Docker, Équipements s'il y a des
// lignes syslog (collecteur), puis les autres sources vues. Changer de
// source retire le filtre qui ne vaut que pour l'autre (unité ↔ conteneur) : sinon la page serait vide.
func ongletsSources(v url.Values, vus []string, traduire func(string) string) []ongletSource {
	actuel := v.Get("job")
	jobs := []string{}
	for _, s := range sourcesConnues {
		if s.Job != "syslog" || slices.Contains(vus, s.Job) || s.Job == actuel {
			jobs = append(jobs, s.Job)
		}
	}
	for _, j := range vus {
		if !slices.Contains(jobs, j) && reValeurChamp.MatchString(j) {
			jobs = append(jobs, j)
		}
	}
	if actuel != "" && !slices.Contains(jobs, actuel) && reValeurChamp.MatchString(actuel) {
		jobs = append(jobs, actuel)
	}
	out := []ongletSource{{Titre: traduire("Tout"), Actif: actuel == "",
		Lien: lienLogsAvec(v, func(w url.Values) { w.Del("job"); w.Del("motif") })}}
	for _, j := range jobs {
		job := j
		titre, classe := sourceLog(job)
		out = append(out, ongletSource{Titre: traduire(titre), Classe: classe, Actif: job == actuel,
			Lien: lienLogsAvec(v, func(w url.Values) {
				w.Set("job", job)
				w.Del("motif")
				if job != "journal" {
					w.Del("unit")
				}
				if job != "docker" {
					w.Del("container")
				}
			})})
	}
	return out
}

// champPropre : filtre mis en évidence pour une source : Unité pour le
// journal système, Conteneur pour Docker ; "" pour les autres.
func champPropre(job string) string {
	switch job {
	case "journal":
		return "unit"
	case "docker":
		return "container"
	}
	return ""
}
