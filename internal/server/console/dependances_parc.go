// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/notif"
)

// Qui a besoin de qui dans le parc (SPEC § 501 et 502). Rien de neuf n'est
// relevé : hôtes des VM, câblage du schéma réseau, dossiers partagés montés et
// dépendances écrites dans Silences.

// Raisons, de la plus sûre à la moins sûre.
const (
	lienHote      = "hote"    // VM ou conteneur système sur son hôte
	lienPartage   = "partage" // dossier partagé monté (NFS, SMB…)
	lienDeclare   = "declare" // dépendance écrite par l'administrateur
	lienBranchee  = "reseau"  // branchée derrière, d'après le schéma réseau
	filtrePartage = `fstype=~"nfs4?|cifs|smb3|smbfs|fuse.sshfs|glusterfs"`
)

var rangLien = map[string]int{lienHote: 0, lienPartage: 1, lienDeclare: 2, lienBranchee: 3}

// besoin : la machine Avec a besoin de l'autre (ou l'inverse, selon la table).
type besoin struct{ Avec, Raison string }

// Texte : la raison, vue depuis la machine qui en a besoin.
func (b besoin) Texte() string {
	return map[string]string{lienHote: "tourne sur %s", lienPartage: "dossier partagé de %s", lienDeclare: "dépendance écrite avec %s",
		lienBranchee: "branchée derrière %s"}[b.Raison]
}

type parcLie struct {
	machines   map[string]flotte.InfoMachine // approuvées
	hauts      map[string][]besoin           // ce dont la machine a besoin
	bas        map[string][]besoin           // ce qui a besoin d'elle
	invites    map[string][]*invite          // VM sans agent, par hôte
	nomVM      map[string]string             // machine → nom de sa VM chez l'hôte, s'il est différent
	genres     map[string]string             // genre du schéma réseau
	sortes     map[string]string             // préréglage SNMP : synology, onduleur…
	conteneurs map[string][]string           // en marche, par machine
	ports      map[string]map[int]bool       // ports ouverts au réseau
	ips        map[string][]string           // adresses, la principale d'abord
}

func (p *parcLie) lier(machine, besoinDe, raison string) {
	if machine == besoinDe || p.machines[machine].Nom == "" || p.machines[besoinDe].Nom == "" {
		return
	}
	for i, b := range p.hauts[machine] {
		if b.Avec != besoinDe {
			continue
		}
		if rangLien[raison] < rangLien[b.Raison] { // une seule raison, la plus sûre
			p.hauts[machine][i].Raison = raison
			for j := range p.bas[besoinDe] {
				if p.bas[besoinDe][j].Avec == machine {
					p.bas[besoinDe][j].Raison = raison
				}
			}
		}
		return
	}
	p.hauts[machine] = append(p.hauts[machine], besoin{besoinDe, raison})
	p.bas[besoinDe] = append(p.bas[besoinDe], besoin{machine, raison})
}

func (c *Console) lireParcLie(ctx context.Context, q *req) *parcLie {
	p := &parcLie{machines: map[string]flotte.InfoMachine{}, hauts: map[string][]besoin{}, bas: map[string][]besoin{}, invites: map[string][]*invite{},
		genres: map[string]string{}, nomVM: map[string]string{}, sortes: map[string]string{}, conteneurs: map[string][]string{}, ports: map[string]map[int]bool{}, ips: map[string][]string{}}
	ms, err := c.machines(ctx)
	c.lectureRatee(ctx, "dépendances du parc", err)
	for _, m := range ms {
		if m.Statut == "approuvee" {
			p.machines[m.Nom] = m
		}
	}
	var donnees *ipam.Donnees
	if c.ipamActif(ctx) {
		if reg, err := ipam.Lire(ctx, c.db); err == nil && reg.Actif {
			donnees, _ = ipam.Charger(ctx, c.db, reg, q.t)
		}
	}
	phys := c.construirePhysique(ctx, q, "", ms, donnees, c.etatsAlertes())
	// VM et conteneurs système : sur leur hôte.
	for nom, hote := range c.lireInvitesPhys(ctx, q, phys).hoteDe {
		p.lier(nom, hote, lienHote)
	}
	invs := c.lireInvites(ctx, q)
	parMac := machinesParMac(invs, phys.macParc)
	for _, inv := range invs {
		if m := parMac[inv]; m != "" && !strings.EqualFold(m, inv.nom) {
			p.nomVM[m] = inv.nom
		}
		if parMac[inv] == "" && phys.parNom.trouver(inv.nom) == "" {
			p.invites[inv.hote] = append(p.invites[inv.hote], inv)
		}
	}
	// Câblage : la première machine du parc au-dessus.
	if c.schemaActif() {
		for _, a := range phys.appareils {
			if a.machine == "" {
				continue
			}
			p.genres[a.machine] = a.genre
			if a.lien != nil && a.lien.source == "hote" {
				continue
			}
			for h := a.parent; h != nil; h = h.parent {
				if h.machine != "" {
					p.lier(a.machine, h.machine, lienBranchee)
					break
				}
			}
		}
	}
	// Dossiers partagés : « serveur:/chemin » ou « //serveur/partage ».
	c.lireEchantillons(ctx, q.t, `count by (instance, device) (last_over_time(node_filesystem_size_bytes{`+filtrePartage+`}[15m]))`, func(e map[string]string, _ float64) {
		if s := serveurPartage(e["device"]); s != "" {
			nom := phys.ipParc[s]
			if nom == "" {
				if _, err := netip.ParseAddr(s); err != nil {
					nom = phys.parNom.trouver(s)
				}
			}
			p.lier(e["instance"], nom, lienPartage)
		}
	})
	deps, err := notif.ListerDependances(ctx, c.db)
	c.lectureRatee(ctx, "dépendances du parc", err)
	for _, d := range deps {
		quoi, val, _ := strings.Cut(d.Enfant, ":")
		for nom, m := range p.machines {
			if quoi == "machine" && nom == val || quoi == "groupe" && m.Groupe == val && val != "" || quoi == "site" && m.Site == val && val != "" {
				p.lier(nom, d.Parent, lienDeclare)
			}
		}
	}
	c.lireEchantillons(ctx, q.t, `max by (instance, name) (last_over_time(node_docker_container_running[15m])) == 1`, func(e map[string]string, _ float64) {
		p.conteneurs[e["instance"]] = append(p.conteneurs[e["instance"]], e["name"])
	})
	c.lireEchantillons(ctx, q.t, `count by (instance, port) (last_over_time(mirador_port_ecoute{adresse!~"127[.].*|::1"}[15m]))`, func(e map[string]string, _ float64) {
		if n, err := strconv.Atoi(e["port"]); err == nil {
			if p.ports[e["instance"]] == nil {
				p.ports[e["instance"]] = map[int]bool{}
			}
			p.ports[e["instance"]][n] = true
		}
	})
	as := map[string][]adresseMachine{}
	c.lireEchantillons(ctx, q.t, `max by (instance, adresse, interface, principale) (last_over_time(mirador_adresse_info[1h]))`, func(e map[string]string, _ float64) {
		if a, err := netip.ParseAddr(e["adresse"]); err == nil && !a.IsLoopback() && !a.IsLinkLocalUnicast() {
			as[e["instance"]] = append(as[e["instance"]], adresseMachine{IP: e["adresse"], Interface: e["interface"], Principale: e["principale"] == "1"})
		}
	})
	for nom, l := range as {
		trierAdresses(l)
		for _, a := range l {
			if !slices.Contains(p.ips[nom], a.IP) && !strings.HasPrefix(a.Interface, "docker") && !strings.HasPrefix(a.Interface, "br-") {
				p.ips[nom] = append(p.ips[nom], a.IP)
			}
		}
	}
	// Équipements relevés en SNMP : adresse et sorte écrites dans la collecte.
	for _, m := range ms {
		if m.Type != "collecteur" || m.Statut != "approuvee" {
			continue
		}
		cfg, err := flotte.ConfigEffective(ctx, c.db, m.ID)
		c.lectureRatee(ctx, "dépendances du parc", err)
		if err != nil || cfg.Collecteur == nil {
			continue
		}
		for _, x := range cfg.Collecteur.SNMP {
			p.sortes[x.Machine] = x.Prereglage
			ip, _, err := net.SplitHostPort(x.Adresse)
			if err != nil {
				ip = x.Adresse // sans port
			}
			if ip != "" && len(p.ips[x.Machine]) == 0 {
				p.ips[x.Machine] = []string{ip}
			}
		}
	}
	// Les autres : l'adresse vue sur le réseau.
	for _, a := range phys.appareils {
		if a.machine != "" && a.ip != "" && len(p.ips[a.machine]) == 0 {
			p.ips[a.machine] = []string{a.ip}
		}
	}
	for _, t := range []map[string][]besoin{p.hauts, p.bas} {
		for _, l := range t {
			slices.SortFunc(l, func(a, b besoin) int {
				return cmp.Or(rangLien[a.Raison]-rangLien[b.Raison], comparerNaturel(a.Avec, b.Avec))
			})
		}
	}
	return p
}

// serveurPartage : « 192.0.2.5:/export », « [2001:db8::1]:/x », « //nas/photos ».
func serveurPartage(device string) string {
	if s, ok := strings.CutPrefix(device, "//"); ok {
		s, _, _ = strings.Cut(s, "/")
		return strings.Trim(s, "[]")
	}
	s, _, ok := strings.Cut(device, ":/")
	if !ok {
		return ""
	}
	if i := strings.LastIndex(s, "@"); i >= 0 { // sshfs : « compte@serveur »
		s = s[i+1:]
	}
	return strings.Trim(s, "[]")
}

// tombentAvec : tout ce qui s'arrête ou devient injoignable avec nom, de
// proche en proche ; chaque machine une fois, avec la raison la plus directe.
func (p *parcLie) tombentAvec(nom string) (out []tombe) {
	vus := map[string]bool{nom: true}
	file := []string{nom}
	for len(file) > 0 {
		n := file[0]
		file = file[1:]
		for _, b := range p.bas[n] {
			if !vus[b.Avec] {
				vus[b.Avec] = true
				file = append(file, b.Avec)
				out = append(out, tombe{Nom: b.Avec, Par: besoin{n, b.Raison}})
			}
		}
	}
	return out
}

type tombe struct {
	Nom string
	Par besoin
}
