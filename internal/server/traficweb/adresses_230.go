// SPDX-License-Identifier: GPL-3.0-or-later

package traficweb

import "mirador-stack/internal/protocole"

// Réglage « Adresses des clients » appliqué aussi par le serveur (revue du
// 16/12, SPEC § 230.2). L'agent masque déjà, mais avec SA configuration :
// entre un changement de réglage et sa prochaine relecture (jusqu'à 1 h),
// il envoyait encore des adresses entières, gardées telles quelles.

// SerieBalayage : métrique de la règle TraficWebScan ; son étiquette
// « adresse » est celle d'un visiteur.
const SerieBalayage = "mirador_web_4xx_adresse_max"

// ClientSelon : adresse d'un client selon le réglage (vide : rien gardé).
func ClientSelon(mode, client string) string {
	switch mode {
	case AdressesAucune:
		return ""
	case AdressesMasquees:
		m, ok := protocole.MasquerClient(client)
		if !ok {
			return ""
		}
		return m
	}
	return client
}

// ComptesSelon : liste de clients selon le réglage. Mode « masquées » :
// deux adresses du même bloc n'en font plus qu'une (comptes additionnés,
// ordre de première apparition gardé). Mode « aucune » : liste vide.
func ComptesSelon(mode string, l []protocole.DirectCompte) []protocole.DirectCompte {
	switch mode {
	case AdressesAucune:
		return nil
	case AdressesMasquees:
	default:
		return l
	}
	out := make([]protocole.DirectCompte, 0, len(l))
	place := make(map[string]int, len(l))
	for _, c := range l {
		nom := ClientSelon(mode, c.Nom)
		if nom == "" {
			continue
		}
		if i, ok := place[nom]; ok {
			out[i].N += c.N
			out[i].E4xx += c.E4xx
			continue
		}
		place[nom] = len(out)
		c.Nom = nom
		out = append(out, c)
	}
	return out
}
