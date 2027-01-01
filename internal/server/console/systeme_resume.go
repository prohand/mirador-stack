// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strconv"

	"mirador-stack/internal/i18n"
)

// Résumé de l'onglet « Système » d'une machine (demande du 20/12, SPEC
// § 248.2) : une tuile par bloc (paquets, services, tâches, PBS), le
// problème en couleur, un clic mène au bloc. Calculé à partir des blocs
// déjà lus pour la page : aucune requête de plus.

// tuileSysteme : une tuile du résumé.
type tuileSysteme struct {
	Titre, Valeur, Note string
	Classe              string // "critique", "avert" ou ""
	Ancre               string // bloc visé (#paquets…)
}

// resumeSystemeL : tuiles dans la langue l ; vide si l'onglet n'a qu'un bloc
// (le résumé n'apprendrait rien).
func resumeSystemeL(d *donneesMachine, l i18n.Langue) []tuileSysteme {
	var out []tuileSysteme
	if d.Paquets != nil {
		out = append(out, tuilePaquetsL(d.Paquets, l))
	}
	if s := d.Services; s != nil {
		t := tuileSysteme{Titre: i18n.T(l, "Services"), Ancre: "services",
			Valeur: i18n.Pluriel(l, float64(s.NbActifs), i18n.Tf(l, "%d actif(s)", s.NbActifs))}
		switch {
		case s.NbEchec > 0:
			t.Note, t.Classe = i18n.Tf(l, "%d en échec", s.NbEchec), "critique"
		case s.NbArretes > 0:
			t.Note, t.Classe = i18n.Pluriel(l, float64(s.NbArretes), i18n.Tf(l, "%d arrêté(s)", s.NbArretes)), "avert"
		}
		out = append(out, t)
	}
	if t, ok := tuileTachesL(d.Taches, l); ok {
		out = append(out, t)
	}
	if p := d.PBS; p != nil {
		n := len(p.Datastores)
		t := tuileSysteme{Titre: "Proxmox Backup Server", Ancre: "pbs",
			Valeur: i18n.Pluriel(l, float64(n), i18n.Tf(l, "%d datastore(s)", n))}
		if p.NbRetard > 0 {
			t.Note, t.Classe = i18n.Tf(l, "%d en retard", p.NbRetard), "avert"
		}
		out = append(out, t)
	}
	if x := d.Cluster; x != nil && x.Vu {
		n := len(x.Noeuds)
		t := tuileSysteme{Titre: i18n.T(l, "Cluster Proxmox"), Ancre: "cluster",
			Valeur: i18n.Pluriel(l, float64(n), i18n.Tf(l, "%d nœud(s)", n))}
		if x.NbProbleme > 0 {
			t.Note, t.Classe = i18n.Tf(l, "%d à regarder", x.NbProbleme), "critique"
		}
		out = append(out, t)
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// tuilePaquetsL : paquets à mettre à jour (onglet « Système » et « Vue
// d'ensemble », SPEC § 261).
func tuilePaquetsL(p *vuePaquets, l i18n.Langue) tuileSysteme {
	t := tuileSysteme{Titre: i18n.T(l, "Paquets"), Ancre: "paquets"}
	switch {
	case p.Nombre > 0:
		t.Valeur = i18n.Tf(l, "%d à mettre à jour", p.Nombre)
		if p.NbSecurite > 0 {
			t.Note, t.Classe = i18n.Tf(l, "dont %d de sécurité", p.NbSecurite), "avert"
		}
	case p.SansCompte:
		t.Valeur = i18n.T(l, "nombre inconnu")
	case p.SansListe:
		t.Valeur = i18n.T(l, "liste non reçue")
	default:
		t.Valeur = i18n.T(l, "à jour")
	}
	if p.Redemarrage {
		if t.Note != "" {
			t.Note += " · "
		}
		t.Note += i18n.T(l, "redémarrage nécessaire")
		if t.Classe == "" {
			t.Classe = "avert"
		}
	}
	return t
}

// tuileTachesL : tâches planifiées vues sur la machine ; faux s'il n'y en a pas.
func tuileTachesL(ta *donneesTaches, l i18n.Langue) (tuileSysteme, bool) {
	if ta == nil || len(ta.Suivies)+len(ta.Detectees) == 0 {
		return tuileSysteme{}, false
	}
	n := len(ta.Suivies) + len(ta.Detectees)
	t := tuileSysteme{Titre: i18n.T(l, "Tâches planifiées"), Ancre: "taches",
		Valeur: strconv.Itoa(n)} // le titre dit déjà « tâches »
	if ta.NbProbleme > 0 {
		t.Note, t.Classe = i18n.Tf(l, "%d à regarder", ta.NbProbleme), "critique"
	}
	return t, true
}
