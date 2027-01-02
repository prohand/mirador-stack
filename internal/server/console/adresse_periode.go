// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/messagerie"
)

// Fiche d'une adresse, ouverte par un chiffre d'un tableau (SPEC § 543) : même
// période que le tableau, pour retrouver le même nombre.

// periodeAdresse : « hier » et « 7j » comptent en jours entiers UTC, comme
// Cybersécurité › Attaques ; un nombre de jours (1 à 7) compte jusqu'à la
// seconde, comme les autres pages. Sans période : 7 jours.
type periodeAdresse struct {
	Cle   string
	Debut time.Time
	Nom   string // « 7 jours », « depuis hier »
}

func lirePeriodeAdresse(q *req, cle string) periodeAdresse {
	switch cle {
	case "hier":
		return periodeAdresse{cle, debutAttaques(false, q.t), q.T("depuis hier")}
	case "7j":
		return periodeAdresse{cle, debutAttaques(true, q.t), q.Tf("%d jours", 7)}
	}
	n, err := strconv.Atoi(cle)
	if err != nil || n < 1 || n > 7 {
		n, cle = 7, ""
	}
	p := periodeAdresse{cle, q.t.Add(-time.Duration(n) * unJour), q.Tf("%d jours", n)}
	if n == 1 {
		p.Nom = q.T("24 heures")
	}
	return p
}

// lienAdresse : la fiche, sur cette période.
func lienAdresse(ip, periode string) string {
	v := url.Values{"ip": {ip}}
	if periode != "" {
		v.Set("periode", periode)
	}
	return "/address?" + v.Encode()
}

// choix : les périodes proposées en haut de la fiche.
func (p periodeAdresse) choix(q *req, ip string) []lienFlux {
	l := []lienFlux{{q.T("Depuis hier"), lienAdresse(ip, "hier"), p.Cle == "hier"}, {q.Tf("%d jours", 7), lienAdresse(ip, ""), p.Cle == "" || p.Cle == "7j" || p.Cle == "7"}}
	if !l[0].Actif && !l[1].Actif {
		l = append([]lienFlux{{majusculeDebut(p.Nom), lienAdresse(ip, p.Cle), true}}, l...)
	}
	return l
}

// portBloque : une ligne du tableau « Bloquée par les pare-feu ».
type portBloque struct {
	PareFeu, Port, Service, Regle string
	N                             int
	Le                            int64
}

// essaisMail : ce que l'adresse a essayé sur un serveur de messagerie.
type essaisMail struct {
	Serveur string // vide : il n'y en a qu'un
	Essais  []essaiMail
	Refus   []messagerie.Refus
	N       int
}

type essaiMail struct {
	messagerie.EssaiBoite
	Service string
}

// portsParPareFeu, boitesParAdresse : lignes montrées dans la fiche.
const portsParPareFeu, boitesParAdresse = 10, 15

func (c *Console) portsAdresse(q *req, ip string, debut time.Time) (l []portBloque, total int, err error) {
	ports, err := c.opt.Flux.Entrants.PortsAdresse(q.r.Context(), ip, debut, q.t, portsParPareFeu)
	for _, x := range ports {
		total += int(x.N)
		p := portBloque{PareFeu: x.PareFeu, Port: x.Port, Service: nomsServices[x.Port], Regle: x.Regle, N: int(x.N), Le: x.Le}
		switch {
		case p.Port == "?":
			p.Port = ""
		case strings.HasPrefix(p.Port, "icmp"): // pas de port : le protocole (SPEC § 547)
			p.Port = "ICMP" + p.Port[len("icmp"):]
		case !strings.Contains(p.Port, "/"):
			p.Port = strings.ToUpper(p.Port)
		}
		l = append(l, p)
	}
	return l, total, err
}

func (c *Console) mailAdresse(q *req, ip string, debut time.Time) (out []essaisMail, total int, err error) {
	if c.opt.Messagerie == nil {
		return nil, 0, nil
	}
	ctx, serveurs := q.r.Context(), c.opt.Messagerie.Liste()
	noms := map[string]string{}
	if len(serveurs) > 1 {
		l, err := messagerie.LireReglages(ctx, c.db)
		if err != nil {
			return nil, 0, err
		}
		for _, r := range l {
			noms[r.ID] = r.Nom
		}
	}
	for _, s := range serveurs {
		l, n, err := s.EssaisAdresse(ctx, ip, debut, boitesParAdresse)
		if err != nil {
			return out, total, err
		}
		x := essaisMail{Serveur: noms[s.ID], N: n}
		for _, e := range l {
			x.Essais = append(x.Essais, essaiMail{e, donneesMail{}.Service(e.Services)})
		}
		if x.Refus, err = s.RefusAdresse(ctx, ip, debut, boitesParAdresse); err != nil {
			return out, total, err
		}
		if total += n; n > 0 || len(x.Refus) > 0 {
			out = append(out, x)
		}
	}
	return out, total, nil
}

// ficheAdresse : période de la fiche ouverte depuis Flux bloqués ; vide : pas
// de fiche (compte en lecture seule, ou sortants : une destination visée).
func (d *donneesFlux) ficheAdresse(q *req) string {
	switch {
	case !q.admin() || d.Sortant:
		return ""
	case d.Periode == "7j", d.Periode == "30j": // une adresse n'est gardée que 7 jours
		return "7"
	}
	return "1"
}
