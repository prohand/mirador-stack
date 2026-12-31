// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"slices"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/notif"
)

// Silences, maintenances et dépendances en phrases (SPEC § 566). La base
// garde les sélecteurs (« {alertname="AgentMuet"} ») : la page les dit avec
// des mots quand ils s'écrivent dans les listes du formulaire. Les autres
// (expression libre) restent montrés tels quels, c'est la seule façon exacte
// de les lire.

// cibleClaire : une cible prête à afficher. Brut : le sélecteur, seulement
// quand il ne se dit pas en mots.
type cibleClaire struct {
	Genre    string // « Machine », « Machines », « Site », « Groupe » (« » : toutes)
	Noms     string // noms à la suite ; des liens pour les machines
	Machines bool
	Plus     int      // machines pas écrites (longue liste)
	Regle    string   // nom technique de l'alerte visée
	Etq      []string // « mesure = réseau »
	Brut     string
	Texte    string // la cible telle qu'enregistrée (info-bulle)
}

const nomsCibleMax = 8

// lireCibleClaire : cible (machine:, site:, groupe: ou sélecteur) en mots.
func lireCibleClaire(texte string) cibleClaire {
	c := cibleClaire{Texte: texte}
	s, ok := decomposerCible(texte)
	if !ok {
		c.Brut = texte
		return c
	}
	c.Regle = s.Regle
	if s.EtqNom == "via" && len(s.Machines) == 0 { // dépendance fournie : le collecteur et tout ce qu'il relève
		c.Genre, c.Noms = "Équipements relevés par", s.EtqValeur
		return c
	}
	if s.EtqNom != "" {
		c.Etq = []string{s.EtqNom + " = " + s.EtqValeur}
	}
	if len(s.Machines) == 1 {
		for debut, genre := range map[string]string{"site:": "Site", "groupe:": "Groupe"} {
			if n, ok := strings.CutPrefix(s.Machines[0], debut); ok {
				c.Genre, c.Noms = genre, n
				return c
			}
		}
	}
	if n := len(s.Machines); n > 0 {
		c.Genre, c.Machines = "Machine", true
		if n > 1 {
			c.Genre = "Machines"
		}
		c.Noms, c.Plus = strings.Join(s.Machines[:min(n, nomsCibleMax)], ", "), max(0, n-nomsCibleMax)
	}
	return c
}

// EnTexte : la cible en une ligne de texte, sans lien (question avant de
// supprimer, calendrier, journal d'audit).
func (c cibleClaire) EnTexte(l i18n.Langue) string {
	if c.Brut != "" {
		return c.Brut
	}
	var mots []string
	if c.Regle != "" {
		mots = append(mots, entreGuillemets(l, i18n.T(l, libelleRegle(c.Regle))))
	}
	if c.Genre != "" {
		m := i18n.T(l, c.Genre) + " " + c.Noms
		if c.Plus > 0 {
			m += " " + i18n.Tf(l, "et %d de plus", c.Plus)
		}
		mots = append(mots, m)
	}
	return strings.Join(append(mots, c.Etq...), " · ")
}

// entreGuillemets : « nom » en français, “nom” en anglais.
func entreGuillemets(l i18n.Langue, s string) string {
	if l == i18n.EN {
		return "“" + s + "”"
	}
	return "« " + s + " »"
}

// inhibitionClaire : une règle de silence en phrase (« Quand « Agent muet »
// est en cours, Mirador fait taire les avertissements et les infos de la même
// machine »). ok = false : sélecteurs libres, montrés tels quels.
func inhibitionClaire(l i18n.Langue, source, cible string, egales []string) (string, bool) {
	s, ok := decomposerInhibition(source, cible, egales)
	if !ok {
		// Écrite à la main : la gravité seule (« {severity=~"warning|info"} »),
		// comme la règle fournie avec Mirador.
		if s, ok = inhibitionGravite(source, cible, egales); !ok {
			return "", false
		}
	}
	return i18n.Tf(l, "Quand « %s » est en cours, Mirador fait taire %s %s.",
		i18n.T(l, libelleRegle(s.Source)), alertesTues(l, s), i18n.T(l, memesEtiquettes(l, s))), true
}

// inhibitionGravite : source simple, cible réduite à une gravité.
func inhibitionGravite(source, cible string, egales []string) (inhibSimple, bool) {
	ms, err := notif.LireSelecteur(cible)
	if err != nil || len(ms) != 1 || ms[0].Name != "severity" {
		return inhibSimple{}, false
	}
	src, ok := decomposerCible(source)
	if !ok || src.Regle == "" {
		return inhibSimple{}, false
	}
	// Mêmes filtres que « toutes les autres alertes » du formulaire.
	r := echapperPromQL(src.Regle)
	return decomposerInhibition(source, `{alertname=~".+", alertname!="`+r+`", `+strings.TrimPrefix(strings.TrimSpace(cible), "{"), egales)
}

// alertesTues : « les avertissements et les infos », « Volume en
// réparation »…
func alertesTues(l i18n.Langue, s inhibSimple) string {
	var g []string
	for _, x := range []struct{ cle, mots string }{{"critical", "les alertes critiques"}, {"warning", "les avertissements"}, {"info", "les infos"}} {
		if s.Gravites[x.cle] {
			g = append(g, i18n.T(l, x.mots))
		}
	}
	if s.Regle != "" {
		n := entreGuillemets(l, i18n.T(l, libelleRegle(s.Regle)))
		if len(g) == 0 {
			return n
		}
		return n + " (" + strings.Join(g, ", ") + ")"
	}
	switch len(g) {
	case 0, 3:
		return i18n.T(l, "toutes les autres alertes")
	case 1:
		return g[0]
	}
	return g[0] + i18n.T(l, " et ") + g[1]
}

// memesEtiquettes : où la règle de silence agit.
func memesEtiquettes(l i18n.Langue, s inhibSimple) string {
	machine, site := s.Egales["instance"], s.Egales["site"]
	switch {
	case s.Autres != "":
		var m []string
		if machine {
			m = append(m, i18n.T(l, "machine"))
		}
		if site {
			m = append(m, i18n.T(l, "site"))
		}
		return i18n.Tf(l, "qui ont les mêmes valeurs (%s)", strings.Join(append(m, s.Autres), ", "))
	case machine: // la même machine est forcément sur le même site
		return i18n.T(l, "de la même machine")
	case site:
		return i18n.T(l, "du même site")
	}
	return i18n.T(l, "de tout le parc")
}

// ligneInhibition, ligneDependance : prêtes à afficher.
type ligneInhibition struct {
	notif.Inhibition
	Phrase string // vide : montrer les sélecteurs
}

type ligneDependance struct {
	notif.Dependance
	Qui cibleClaire
}

// ligneSilence : un silence et sa cible en mots.
type ligneSilence struct {
	notif.Silence
	Quoi cibleClaire
}

// regleNommee : une alerte dans une liste de choix : la valeur envoyée reste
// le nom technique.
type regleNommee struct{ Nom, Titre string }

// nommerRegles : rangées par nom affiché. Deux règles au même nom affiché (une
// règle et celle du modèle qui la remplace) gardent leur nom technique à côté.
func nommerRegles(l i18n.Langue, noms []string) []regleNommee {
	vus := map[string]int{}
	out := make([]regleNommee, 0, len(noms))
	for _, n := range noms {
		t := i18n.T(l, libelleRegle(n))
		vus[t]++
		out = append(out, regleNommee{n, t})
	}
	for i := range out {
		if vus[out[i].Titre] > 1 {
			out[i].Titre += " (" + out[i].Nom + ")"
		}
	}
	slices.SortFunc(out, func(a, b regleNommee) int { return strings.Compare(nomRegleDe(a.Titre), nomRegleDe(b.Titre)) }) // sans accents
	return out
}

// titresRegles : « Agent muet, Proxmox muet », pour une phrase.
func titresRegles(l i18n.Langue, noms []string) string {
	out := make([]string, len(noms))
	for i, n := range noms {
		out[i] = i18n.T(l, libelleRegle(n))
	}
	return strings.Join(out, ", ")
}
