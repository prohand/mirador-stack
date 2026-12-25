// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"sort"
	"strings"
)

// Vue physique, UniFi (retour du 13/12) : ports agrégés (LAG) et table
// des MAC des ports. Une passerelle d'un autre fabricant (OPNsense) n'est
// pas un client du contrôleur : seule la table des MAC de son port la
// montre. Séries envoyées par le collecteur (0.6.x et plus) :
//   - mirador_unifi_port_lag_info{name, port_num, lag} : port membre du
//     LAG dont le maître est « lag » ;
//   - mirador_unifi_port_mac_info{name, port_num, mac} : adresse apprise
//     (ports de 8 adresses au plus : pas les liaisons) ;
//   - mirador_unifi_port_macs{name, port_num} : nombre d'adresses.

// lagUniFi : ports agrégés d'un équipement UniFi.
type lagUniFi struct {
	maitre  map[string]string   // nom \x00 port → port maître
	membres map[string][]string // nom \x00 maître → ports (maître compris), triés
}

// lireLAG : LAG des équipements UniFi.
func (c *Console) lireLAG(ctx context.Context, q *req) lagUniFi {
	lg := lagUniFi{maitre: map[string]string{}, membres: map[string][]string{}}
	c.lireEchantillons(ctx, q.t, `last_over_time(mirador_unifi_port_lag_info[15m])`, func(e map[string]string, _ float64) {
		nom, port, m := e["name"], e["port_num"], e["lag"]
		if nom == "" || port == "" || m == "" {
			return
		}
		lg.maitre[nom+"\x00"+port] = m
		lg.maitre[nom+"\x00"+m] = m
	})
	for k, m := range lg.maitre {
		nom, port, _ := strings.Cut(k, "\x00")
		km := nom + "\x00" + m
		lg.membres[km] = append(lg.membres[km], port)
	}
	for k, ps := range lg.membres {
		sort.Slice(ps, func(i, j int) bool { return numeroPort(ps[i]) < numeroPort(ps[j]) })
		lg.membres[k] = ps
	}
	return lg
}

// port : port à utiliser (le maître pour un membre de LAG) et son nom
// affiché (« Port 12+13 » pour un LAG).
func (lg lagUniFi) port(nom, port string) (num, libelle string) {
	if port == "" {
		return "", ""
	}
	m, ok := lg.maitre[nom+"\x00"+port]
	if !ok {
		return port, "Port " + port
	}
	return m, "Port " + strings.Join(lg.membres[nom+"\x00"+m], "+")
}

// ports : ports d'un LAG (nil : port simple).
func (lg lagUniFi) ports(nom, maitre string) []string {
	if ps := lg.membres[nom+"\x00"+maitre]; len(ps) > 1 {
		return ps
	}
	return nil
}

// placerMacsUniFi : appareils du parc vus seulement dans la table des MAC
// d'un port UniFi (pas clients du contrôleur, pas encore placés). Seules
// les adresses d'une machine du parc sont placées (agent, ou adresse de
// l'IPAM nommée comme une machine) : pas de puces « inconnu » de plus.
// Un port qui porte un équipement UniFi (borne, switch) mène à d'autres
// appareils : ignoré.
func (c *Console) placerMacsUniFi(ctx context.Context, q *req, p *physique, lg lagUniFi, vitesse map[string]float64) {
	type place struct{ nom, port string }
	parPort := map[place][]string{}
	var ordre []place
	c.lireEchantillons(ctx, q.t, `last_over_time(mirador_unifi_port_mac_info[15m])`, func(e map[string]string, _ float64) {
		mac := macNorm(e["mac"])
		num, _ := lg.port(e["name"], e["port_num"])
		if mac == "" || num == "" {
			return
		}
		pl := place{e["name"], num}
		if parPort[pl] == nil {
			ordre = append(ordre, pl)
		}
		if !slicesContient(parPort[pl], mac) {
			parPort[pl] = append(parPort[pl], mac)
		}
	})
	if len(ordre) == 0 {
		return
	}
	switchs := map[string]*appareilPhys{}
	for _, a := range p.appareils {
		if a.nomUniFi != "" && !p.homonymes[a.nomUniFi] {
			switchs[a.nomUniFi] = a
		}
	}
	sort.Slice(ordre, func(i, j int) bool {
		if ordre[i].nom != ordre[j].nom {
			return ordre[i].nom < ordre[j].nom
		}
		return numeroPort(ordre[i].port) < numeroPort(ordre[j].port)
	})
	lie := func(a *appareilPhys) bool {
		for _, l := range p.liens {
			if l.a == a || l.b == a {
				return true
			}
		}
		return false
	}
	for _, pl := range ordre {
		sw := switchs[pl.nom]
		if sw == nil {
			continue
		}
		macs := parPort[pl]
		vers := false
		for _, m := range macs {
			if a := p.parMac[m]; a != nil && a.nomUniFi != "" && a != sw {
				vers = true // borne ou switch UniFi derrière ce port
			}
		}
		if vers {
			continue
		}
		num, libelle := lg.port(pl.nom, pl.port)
		for _, m := range macs {
			a := p.parAdresse(m)
			if a == nil || a == sw || a.machine == "" || lie(a) {
				continue
			}
			v := vitesse[pl.nom+"\x00"+num]
			l := p.relier(sw, libelle, a, "", v, "unifi", false, false)
			l.noterCompteur(sw, "u:"+pl.nom+"\x00"+num)
			l.noterLAG(lg.ports(pl.nom, num))
		}
	}
}

// slicesContient : s contient v.
func slicesContient(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
