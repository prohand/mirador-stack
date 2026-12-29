// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"

	"mirador-stack/internal/i18n"
)

// Page Machines, nouvelle présentation (maquette validée le 22/11, SPEC
// § 120) : quatre cases d'état, demande d'approbation en bandeau, une tuile
// par machine (jauges CPU, mémoire, disque et pastilles de problème) ; le
// tableau reste à un clic (choix gardé par le navigateur).
//
// Coût : les mesures sont celles de la vue d'ensemble (même fonction, mêmes
// requêtes, gardées dans le cache de requêtes de la console) ; rien en base.

// casesMachines : les quatre cases du haut (tout le parc, sans filtre).
type casesMachines struct {
	EnLigne, Approuvees, Muettes, EnAttente int
	PctEnLigne, PctMuettes                  int // largeurs de la barre (en %)
	NomsMuettes                             string
	ARegarder                               int
	DetailRegarder                          string
	Paquets, Securite                       int
	DetailPaquets                           string
	// MachinesPaquets : machines qui ont des paquets à mettre à jour (retour
	// du 25/11 : le total des paquets de toutes les machines se lisait mal).
	MachinesPaquets int
	// MachinesSecurite : machines qui ont des paquets de sécurité, le grand
	// chiffre de la case « Mises à jour de sécurité » (retour du 10/12 :
	// « 20 machines à mettre à jour » pour un seul paquet normal sur
	// presque toutes, ce qui demande d'agir était noyé ; SPEC § 183.7).
	MachinesSecurite int
	// Listes brutes, pour écrire les textes dans la langue de la page
	// (SPEC § 159) : NomsMuettesL, DetailRegarderL, DetailPaquetsL.
	muettes, paquets []string
	// securite : machines à paquets de sécurité, avec leur nombre.
	securite []machineSecurite
	regarder []machineARegarder
}

// machineSecurite : une machine de la case « Mises à jour de sécurité ».
type machineSecurite struct {
	nom string
	n   int // paquets de sécurité
}

// machineARegarder : une machine de la case « À regarder » et sa raison.
type machineARegarder struct {
	nom      string
	muette   bool
	majEchec bool
	disque   *ligneParc // disque bientôt plein (nom et délai)
	alertes  int
	alerte   string // son nom, s'il n'y en a qu'une
}

// tuileMachine : une machine (ou un collecteur avec ses équipements).
type tuileMachine struct {
	vueMachine
	M           *ligneParc // mesures (nil : aucune, équipement sans agent…)
	Point       string     // ok, attention, erreur
	Icone       string
	Equipements []puceEquipement // collecteur : équipements relevés du même bloc
	// Collecteur : nombre d'équipements relevés du bloc ; pastilles gardées
	// pour ceux en difficulté seulement, 4 au plus (Autres : le reste). Les
	// équipements ont leur tuile : la tuile du collecteur ne grandit pas
	// avec le parc (question du 22/11).
	NbEquipements, Autres int
}

// pucesMax : pastilles d'équipements en difficulté dans la tuile d'un collecteur.
const pucesMax = 4

// puceEquipement : un équipement dans la tuile de son collecteur.
type puceEquipement struct {
	Nom, Point string
	Prises     int // alertes prises en charge (infobulle de l'aperçu)
}

// problemeMachine : la machine a un problème à regarder. Les paquets de
// sécurité n'en sont pas un : ils ont leur case et leur filtre (SPEC § 546 ;
// avant, « À regarder 2 » menait à « Problèmes (13) »).
func problemeMachine(v vueMachine, m *ligneParc) bool {
	return v.Muette || v.VuLe == 0 || v.MajEchec != "" || m != nil && (m.Alertes > 0 || m.PleinDans != "")
}

// pointMachine : couleur du point d'une machine.
func pointMachine(v vueMachine, m *ligneParc) string {
	switch {
	case v.Muette || v.VuLe == 0:
		return "erreur"
	case v.MajEchec != "":
		return "erreur"
	case m != nil && (m.Alertes > 0 || m.PleinDans != "" || m.PaquetsSecurite > 0):
		return "attention"
	}
	return "ok"
}

// iconeMachine : collecteur, équipement relevé, ou machine à agent.
func iconeMachine(v vueMachine) string {
	switch {
	case v.Collecteur():
		return "reseau"
	case strings.Contains(strings.ToLower(v.Env), "stockage"), strings.Contains(strings.ToLower(v.Env), "nas"):
		return "stockage"
	case strings.Contains(strings.ToLower(v.Env), "firewall"), strings.Contains(strings.ToLower(v.Env), "pare-feu"):
		return "bouclier"
	case v.ReleveePar != "":
		return "routeur"
	case strings.Contains(strings.ToLower(v.Env), "physique"):
		return "carte-mere"
	}
	return "ecran"
}

// tuilesDe : tuiles d'un bloc ; un équipement placé sous son collecteur
// (Sous) a sa tuile, juste après lui, et une puce dans la tuile du
// collecteur (retour du 22/11 : « il manque des machines » quand
// l'équipement n'était qu'une puce).
func tuilesDe(ms []vueMachine, mesures map[string]*ligneParc) []tuileMachine {
	var out []tuileMachine
	for _, v := range ms {
		m := mesures[v.Nom]
		if v.Sous {
			for i := len(out) - 1; i >= 0; i-- {
				if out[i].Nom == v.ReleveePar {
					t := &out[i]
					t.NbEquipements++
					if p := pointMachine(v, m); p != "ok" {
						if len(t.Equipements) < pucesMax {
							t.Equipements = append(t.Equipements, puceEquipement{Nom: v.Nom, Point: p})
						} else {
							t.Autres++
						}
					}
					break
				}
			}
		}
		out = append(out, tuileMachine{vueMachine: v, M: m, Point: pointMachine(v, m), Icone: iconeMachine(v)})
	}
	return out
}

// calculerCases : cases du haut de la page.
func calculerCases(ms []vueMachine, mesures map[string]*ligneParc, enAttente int) casesMachines {
	c := casesMachines{Approuvees: len(ms), EnAttente: enAttente}
	for _, v := range ms {
		m := mesures[v.Nom]
		if v.Muette || v.VuLe == 0 {
			c.Muettes++
			c.muettes = append(c.muettes, v.Nom)
		} else {
			c.EnLigne++
		}
		switch {
		case v.Muette || v.VuLe == 0:
			c.regarder = append(c.regarder, machineARegarder{nom: v.Nom, muette: true})
		case v.MajEchec != "":
			c.regarder = append(c.regarder, machineARegarder{nom: v.Nom, majEchec: true})
		case m != nil && m.PleinDans != "":
			c.regarder = append(c.regarder, machineARegarder{nom: v.Nom, disque: m})
		case m != nil && m.Alertes > 0:
			c.regarder = append(c.regarder, machineARegarder{nom: v.Nom, alertes: m.Alertes, alerte: m.AlerteNom})
		}
		if m != nil && m.Paquets > 0 {
			c.MachinesPaquets++
			c.Paquets += m.Paquets
			c.Securite += m.PaquetsSecurite
			if m.PaquetsSecurite > 0 {
				c.paquets = append(c.paquets, v.Nom)
				c.MachinesSecurite++
				c.securite = append(c.securite, machineSecurite{nom: v.Nom, n: m.PaquetsSecurite})
			}
		}
	}
	c.ARegarder = len(c.regarder)
	// Textes en français (gardés pour les autres appelants et les tests).
	c.NomsMuettes = c.NomsMuettesL(string(i18n.FR))
	c.DetailRegarder = c.DetailRegarderL(string(i18n.FR))
	c.DetailPaquets = c.DetailPaquetsL(string(i18n.FR))
	if c.Approuvees > 0 {
		c.PctEnLigne = c.EnLigne * 100 / c.Approuvees
		c.PctMuettes = 100 - c.PctEnLigne
	}
	return c
}

// NomsMuettesL : machines muettes (case « Muettes »), dans la langue
// donnée (« fr » ou « en », fonction langue des gabarits).
func (c casesMachines) NomsMuettesL(langue string) string {
	return resumeNomsL(i18n.Lire(langue), c.muettes)
}

// DetailRegarderL : « web : mise à jour en échec · nas : disque plein dans 3 j ».
func (c casesMachines) DetailRegarderL(langue string) string {
	l := i18n.Lire(langue)
	textes := make([]string, 0, len(c.regarder))
	for _, r := range c.regarder {
		switch {
		case r.muette:
			textes = append(textes, i18n.Tf(l, "%s : muette", r.nom))
		case r.majEchec:
			textes = append(textes, i18n.Tf(l, "%s : mise à jour en échec", r.nom))
		case r.disque != nil:
			textes = append(textes, i18n.Tf(l, "%s : disque %s", r.nom, r.disque.PleinTexte(l)))
		case r.alertes == 1 && r.alerte != "":
			textes = append(textes, i18n.Tf(l, "%s : %s", r.nom, i18n.T(l, r.alerte)))
		default:
			textes = append(textes, accorderTexteL(l, i18n.Tf(l, "%s : %d alerte(s)", r.nom, r.alertes)))
		}
	}
	return resumeNomsL(l, textes)
}

// DetailPaquetsL : « 73 paquets en tout, dont 2 de sécurité (a) ».
func (c casesMachines) DetailPaquetsL(langue string) string {
	l := i18n.Lire(langue)
	switch {
	case c.Securite > 0:
		return accorderTexteL(l, i18n.Tf(l, "%d paquet(s) en tout, dont %d de sécurité", c.Paquets, c.Securite)) + " (" + resumeNomsL(l, c.paquets) + ")"
	case c.Paquets > 0:
		return accorderTexteL(l, i18n.Tf(l, "%d paquet(s) en tout, aucun de sécurité", c.Paquets))
	}
	return ""
}

// DetailSecuriteL : « proxy (2 paquets) · web (1 paquet) », les machines
// qui ont des paquets de sécurité ; vide s'il n'y en a pas.
func (c casesMachines) DetailSecuriteL(langue string) string {
	l := i18n.Lire(langue)
	textes := make([]string, 0, len(c.securite))
	for _, s := range c.securite {
		textes = append(textes, accorderTexteL(l, i18n.Tf(l, "%s (%d paquet(s))", s.nom, s.n)))
	}
	return resumeNomsL(l, textes)
}

// AutresMajL : « + 19 machines avec des mises à jour normales » (machines
// à paquets sans paquet de sécurité) ; vide s'il n'y en a pas.
func (c casesMachines) AutresMajL(langue string) string {
	n := c.MachinesPaquets - c.MachinesSecurite
	if n <= 0 {
		return ""
	}
	l := i18n.Lire(langue)
	return accorderTexteL(l, i18n.Tf(l, "+ %d machine(s) avec des mises à jour normales", n))
}

// resumeNoms : « a, b, c » ou « a, b, c et 4 autres ».
func resumeNoms(l []string) string { return resumeNomsL(i18n.FR, l) }

// resumeNomsL : resumeNoms dans une langue.
func resumeNomsL(l i18n.Langue, noms []string) string {
	if len(noms) <= 3 {
		return strings.Join(noms, " · ")
	}
	debut := strings.Join(noms[:3], " · ")
	if len(noms) == 4 {
		return i18n.Tf(l, "%s et 1 autre", debut)
	}
	return i18n.Tf(l, "%s et %d autres", debut, len(noms)-3)
}

// Sous : ligne sous le nom de la tuile.
func (t tuileMachine) Sous() string { return t.SousL(string(i18n.FR)) }

// SousL : Sous dans une langue (« fr » ou « en », fonction langue des
// gabarits : {{.SousL langue}}).
func (t tuileMachine) SousL(langue string) string {
	l := i18n.Lire(langue)
	var p []string
	switch {
	case t.Collecteur():
		p = append(p, i18n.T(l, "collecteur"))
	case t.ReleveePar != "":
		if t.Env != "" {
			p = append(p, t.Env)
		}
		p = append(p, i18n.T(l, "relevé par")+" "+t.ReleveePar)
	default:
		for _, x := range []string{t.Env, t.Groupe} {
			if x != "" {
				p = append(p, x)
			}
		}
	}
	if t.Version != "" {
		if t.Collecteur() {
			p = append(p, t.Version)
		} else {
			p = append(p, "agent "+t.Version)
		}
	}
	return strings.Join(p, " · ")
}
