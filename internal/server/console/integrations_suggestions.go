// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Suggestions détectées (demande du 21/12, SPEC § 259.3) : en haut de la
// page Intégrations, « repéré sur vos machines » quand un agent voit un
// port ouvert qui trahit un logiciel dont la carte est encore à configurer
// (Proxmox sur 8006, un site web sur 443…). Rien n'est activé tout seul :
// la suggestion mène à la page de réglage.
//
// Coût : une requête instantanée sur mirador_port_ecoute (déjà envoyée par
// les agents pour les propositions de sondes), filtrée sur une poignée de
// ports ; seulement à l'affichage de la page, jamais en fond.

// indicesPorts : port ouvert → carte qu'il suggère. Ports choisis parce
// qu'ils ne servent qu'à ce logiciel (8443 ou 8080, trop courants, sont
// écartés : ils suggéreraient n'importe quoi).
var indicesPorts = []struct {
	port int
	cle  string
	nom  string
}{
	{8006, "proxmox", "Proxmox VE"},
	{8007, "sauv-pbs", "Proxmox Backup Server"},
	{2179, "hyperv", "Hyper-V"}, // connexion aux consoles de VM (vmms)
	{2375, "docker", "Docker"},  // API Docker sans TLS
	{2376, "docker", "Docker"},  // API Docker avec TLS
	{9443, "docker", "Docker"},  // Portainer
	{443, "sondes", "Sondes"},   // un site web : une sonde HTTP le surveille
	{80, "sondes", "Sondes"},    // idem
}

// maxSuggestionsInteg : au plus ce nombre de lignes (la page reste courte).
const maxSuggestionsInteg = 5

// suggestionIntegration : une ligne de « Repéré sur vos machines ».
type suggestionIntegration struct {
	Cle      string
	Nom      string
	Texte    string // « vu sur pve1, pve2 (port 8006) »
	Lien     string
	Machines []string
	Port     int
}

// suggerer : suggestions pour les cartes encore à configurer (état
// « vide »), ni cachées par le compte. vus : port → machines où il est
// ouvert. Une carte n'est suggérée qu'une fois (premier port trouvé, dans
// l'ordre d'indicesPorts).
func suggerer(cartes map[string]carteIntegration, masq map[string]bool, vus map[int][]string) []suggestionIntegration {
	var out []suggestionIntegration
	deja := map[string]bool{}
	for _, ind := range indicesPorts {
		k, ok := cartes[ind.cle]
		ms := vus[ind.port]
		if !ok || k.Etat != "vide" || masq[ind.cle] || deja[ind.cle] || len(ms) == 0 {
			continue
		}
		deja[ind.cle] = true
		s := suggestionIntegration{Cle: ind.cle, Nom: k.Nom, Lien: k.Lien, Machines: ms, Port: ind.port}
		// Sondes : la page de la machine propose déjà la sonde toute prête.
		if ind.cle == "sondes" {
			s.Lien = "/machines/" + url.PathEscape(ms[0]) + "#sondes"
		}
		out = append(out, s)
		if len(out) == maxSuggestionsInteg {
			break
		}
	}
	return out
}

// suggestionsIntegrations : lit les ports vus par les agents et prépare
// les lignes, textes traduits.
func (c *Console) suggestionsIntegrations(ctx context.Context, q *req, d donneesIntegrations, masq map[string]bool) []suggestionIntegration {
	if c.lecteur == nil {
		return nil
	}
	cartes := map[string]carteIntegration{}
	for _, f := range d.Familles {
		for _, k := range f.Cartes {
			cartes[k.Cle] = k
		}
	}
	// Rien à suggérer : pas la peine d'interroger les métriques.
	utile := false
	for _, ind := range indicesPorts {
		if k, ok := cartes[ind.cle]; ok && k.Etat == "vide" && !masq[ind.cle] {
			utile = true
			break
		}
	}
	if !utile {
		return nil
	}
	ports := make([]string, 0, len(indicesPorts))
	for _, ind := range indicesPorts {
		ports = append(ports, strconv.Itoa(ind.port))
	}
	ech, err := c.instantParc(ctx, `max by (instance, port) (last_over_time(mirador_port_ecoute{port=~"`+strings.Join(ports, "|")+`"}[15m]))`, q.t)
	if err != nil {
		return nil
	}
	vus := map[int][]string{}
	for _, e := range ech {
		p, err := strconv.Atoi(e.Etiquettes.Get("port"))
		if m := e.Etiquettes.Get("instance"); err == nil && m != "" {
			vus[p] = append(vus[p], m)
		}
	}
	for p := range vus {
		sort.Strings(vus[p])
	}
	out := suggerer(cartes, masq, vus)
	for i := range out {
		s := &out[i]
		noms := s.Machines
		plus := ""
		if len(noms) > 3 {
			plus = " " + accorderTexteL(q.l, q.Tf("et %d autre(s)", len(noms)-3))
			noms = noms[:3]
		}
		s.Texte = q.Tf("vu sur %s (port %d)", strings.Join(noms, ", ")+plus, s.Port)
		if s.Cle == "sondes" {
			s.Texte = q.Tf("site web vu sur %s (port %d) : une sonde prévient s'il tombe", strings.Join(noms, ", ")+plus, s.Port)
		}
	}
	return out
}
