// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/netip"
	"slices"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Schéma réseau, retouches de lisibilité (SPEC § 255) : site déduit des
// sous-réseaux, état du collecteur, nombre d'alertes sur les boîtes.

// reseauxDuSite : sous-réseaux d'un site ("" : tous). Un sous-réseau sans
// site prend celui de ses machines du parc, s'il n'y en a qu'un (SPEC
// § 255.3) : il n'est plus rangé à part dans « Sans site ». Le site
// déduit est écrit dans le Reseau rendu (copie, l'IPAM n'est pas changé).
func reseauxDuSite(d *ipam.Donnees, site string, ms []flotte.InfoMachine) []ipam.Reseau {
	if d == nil {
		return nil
	}
	tous := d.Reseaux("")
	siteMachine := map[string]string{}
	for _, m := range ms {
		siteMachine[m.Nom] = m.Site
	}
	// Sites des machines vues dans chaque sous-réseau sans site.
	sansSite := map[netip.Prefix]map[string]bool{}
	for _, r := range tous {
		if r.Site == "" {
			sansSite[r.Prefixe] = map[string]bool{}
		}
	}
	if len(sansSite) > 0 {
		for _, a := range d.Toutes() {
			if a.Machine == "" || a.Libre {
				continue
			}
			st := premierNonVide(a.Site, siteMachine[a.Machine])
			if st == "" {
				continue
			}
			if r, ok := d.ReseauDe(a.IP); ok && sansSite[r.Prefixe] != nil {
				sansSite[r.Prefixe][st] = true
			}
		}
	}
	var out []ipam.Reseau
	for _, r := range tous {
		if vus := sansSite[r.Prefixe]; len(vus) == 1 {
			for st := range vus {
				r.Site = st
			}
		}
		if site == "" || r.Site == site {
			out = append(out, r)
		}
	}
	return out
}

// avisCollecteurs : une ligne par collecteur muet, au-dessus du dessin
// (SPEC § 255.5), plutôt que tous ses équipements en rouge.
func (q *req) avisCollecteurs(muets map[string]int) []string {
	noms := make([]string, 0, len(muets))
	for n := range muets {
		noms = append(noms, n)
	}
	slices.Sort(noms)
	var out []string
	for _, n := range noms {
		out = append(out, accorderTexteL(q.l, q.Tf("Collecteur « %s » sans nouvelles : %d équipement(s) relevé(s) en gris, état inconnu.", n, muets[n])))
	}
	return out
}
