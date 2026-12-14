// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"hash/fnv"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/traficweb"
)

// Trafic web rangé en trois pages (demande du 14/12 « c'est le bazar »,
// SPEC § 219.15) : ce fichier porte la page « Sources », la page
// « Réglages › Trafic web » et l'onglet « Trafic web » d'une machine.
// Aucune requête de plus : les mêmes lectures que l'ancienne page unique
// (sourcesTW), seulement rangées autrement.

// resumeSourcesTW : bandeau de la page « Trafic » et pastille de l'onglet
// « Sources ».
type resumeSourcesTW struct {
	Total, ACorriger  int
	MachinesACorriger []string // machines qui ont une source à corriger
	Anciens           []string // agents à mettre à jour (ne lisent rien)
}

// ligneSourceTW : une ligne du tableau unique des sources.
type ligneSourceTW struct {
	sourceTW
	MachineID     int64
	Machine, Lien string
	Exclue        bool
	Ancre         string // carte « À corriger » de la source, "" sans carte
	Action        string // texte du lien vers la carte : Corriger, Compléter, Format
	rang          int
}

// correctionTW : carte « À corriger » d'une source.
type correctionTW struct {
	ligneSourceTW
	Perso  bool // champ « Format personnalisé » possible (pas Traefik ni Caddy)
	Ouvert bool // champ montré ouvert
}

// repliLigneTW : une page de métriques, toutes machines confondues.
type repliLigneTW struct {
	repliTW
	MachineID int64
	Machine   string
}

// donneesSourcesTW : page « Sources ».
type donneesSourcesTW struct {
	Desactive   bool
	Onglet      ongletsTW
	Machine     string // filtre (lien depuis la page d'une machine)
	Lignes      []ligneSourceTW
	Corrections []correctionTW
	Machines    []machineTW
	Replis      []repliLigneTW
	// Agents : machines à qui ajouter une page de métriques (id, nom).
	Agents        [][2]string
	Retour        string
	ExempleFormat string
}

// ongletsTW : barre « Trafic | Sources » des deux pages.
type ongletsTW struct {
	Actif, LienTrafic, LienSources, LienRequetes string
	ACorriger                                    int
}

// etatsACorrigerTW : la source ne donne rien tant qu'on n'y touche pas.
var etatsACorrigerTW = map[string]bool{"illisible": true, "droits": true, "format": true}

// rangSourceTW : ordre du tableau : à corriger, à compléter, en attente,
// lues, non suivies.
func rangSourceTW(s sourceTW) int {
	switch {
	case !s.Suivi:
		return 4
	case etatsACorrigerTW[s.Etat]:
		return 0
	case s.Aide != nil:
		return 1
	case s.Etat == "attente":
		return 2
	}
	return 3
}

// ancreSourceTW : ancre stable d'une source (même valeur depuis la page
// d'une machine) : identifiant de la machine et empreinte du nom.
func ancreSourceTW(id int64, source string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(source))
	return "s" + strconv.FormatInt(id, 10) + "-" + strconv.FormatUint(uint64(h.Sum32()), 36)
}

// resumerSourcesTW : bandeau, à partir des sources déjà lues (machine :
// filtre de la page, "" pour toutes).
func resumerSourcesTW(ms []machineTW, machine string) resumeSourcesTW {
	var r resumeSourcesTW
	for _, m := range ms {
		if machine != "" && m.Nom != machine {
			continue
		}
		if m.AgentAncien && !m.Exclue {
			r.Anciens = append(r.Anciens, m.Nom)
		}
		corriger := false
		for _, s := range m.Sources {
			if !s.Suivi || m.Exclue {
				continue
			}
			r.Total++
			if etatsACorrigerTW[s.Etat] {
				r.ACorriger++
				corriger = true
			}
		}
		if corriger {
			r.MachinesACorriger = append(r.MachinesACorriger, m.Nom)
		}
	}
	return r
}

// lignesSourcesTW : tableau unique et cartes « À corriger » (machine :
// filtre, "" pour toutes).
func lignesSourcesTW(q *req, ms []machineTW, machine string, admin bool) ([]ligneSourceTW, []correctionTW) {
	var lignes []ligneSourceTW
	for _, m := range ms {
		if machine != "" && m.Nom != machine {
			continue
		}
		for _, s := range m.Sources {
			l := ligneSourceTW{sourceTW: s, MachineID: m.ID, Machine: m.Nom, Lien: m.Lien, Exclue: m.Exclue, rang: rangSourceTW(s)}
			if m.Exclue {
				l.rang = 4
			}
			lignes = append(lignes, l)
		}
	}
	sort.SliceStable(lignes, func(i, j int) bool {
		a, b := lignes[i], lignes[j]
		if a.rang != b.rang {
			return a.rang < b.rang
		}
		if a.Machine != b.Machine {
			return a.Machine < b.Machine
		}
		return a.Source < b.Source
	})
	var cartes []correctionTW
	for i := range lignes {
		l := &lignes[i]
		if !l.Suivi || l.Exclue {
			continue
		}
		perso := admin && l.CleServeur != "traefik" && l.CleServeur != "caddy" && l.Etat != "droits"
		switch {
		case etatsACorrigerTW[l.Etat]:
			l.Action = q.T("Corriger")
		case l.Aide != nil:
			l.Action = q.T("Compléter")
		case l.FormatPerso != "" && perso:
			l.Action = q.T("Format")
		default:
			continue
		}
		l.Ancre = ancreSourceTW(l.MachineID, l.Source)
		cartes = append(cartes, correctionTW{ligneSourceTW: *l, Perso: perso,
			Ouvert: l.FormatPerso != "" || l.Etat == "illisible" || l.Etat == "format"})
	}
	return lignes, cartes
}

// pageSourcesTW : GET /web-traffic/sources.
func (c *Console) pageSourcesTW(q *req) {
	if !c.traficWebActif() {
		c.rendreCode(q, http.StatusNotFound, "trafic-web-sources", "Trafic web", "trafic-web", donneesSourcesTW{Desactive: true})
		return
	}
	ctx := q.r.Context()
	v := q.r.URL.Query()
	d := donneesTW{Machine: filtreTW(v, "machine")}
	c.sourcesTW(ctx, q, &d)
	s := donneesSourcesTW{Machine: d.Machine, ExempleFormat: d.ExempleFormat}
	if s.Machine != "" && !slices.Contains(d.Machines, s.Machine) {
		s.Machine = ""
	}
	s.Retour = "/web-traffic/sources"
	if s.Machine != "" {
		s.Retour += "?machine=" + url.QueryEscape(s.Machine)
	}
	s.Onglet = ongletsTW{Actif: "sources", LienTrafic: lienTW(v, "", ""), LienSources: s.Retour, LienRequetes: "/web-traffic/requests", ACorriger: d.Resume.ACorriger}
	if s.Machine != "" {
		s.Onglet.LienRequetes += "?machine=" + url.QueryEscape(s.Machine)
	}
	s.Lignes, s.Corrections = lignesSourcesTW(q, d.Sources, s.Machine, q.admin())
	for _, m := range d.Sources {
		if s.Machine != "" && m.Nom != s.Machine {
			continue
		}
		s.Machines = append(s.Machines, m)
		for _, r := range m.Replis {
			s.Replis = append(s.Replis, repliLigneTW{repliTW: r, MachineID: m.ID, Machine: m.Nom})
		}
	}
	// Machines à agent (une page de métriques sert justement quand aucun
	// journal n'est trouvé : la machine n'a alors aucune source).
	ms, _ := c.machines(ctx)
	for _, m := range ms {
		if m.Type == "agent" && m.Statut == "approuvee" && (s.Machine == "" || m.Nom == s.Machine) {
			s.Agents = append(s.Agents, [2]string{strconv.FormatInt(m.ID, 10), m.Nom})
		}
	}
	sort.Slice(s.Agents, func(i, j int) bool { return s.Agents[i][1] < s.Agents[j][1] })
	c.rendre(q, "trafic-web-sources", "Trafic web", "trafic-web", s)
}

// donneesReglagesTW : Réglages › Trafic web.
type donneesReglagesTW struct {
	Actif         bool
	SansDetail    bool
	Erreurs24h    bool
	Adresses      string
	ChoixAdresses [][2]string
}

// pageReglagesTW : GET /settings/web-traffic (lisible par tous, comme les
// autres réglages ; formulaires pour les administrateurs).
func (c *Console) pageReglagesTW(q *req) {
	reg, err := traficweb.Lire(q.r.Context(), c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	d := donneesReglagesTW{Actif: c.traficWebActif(), SansDetail: reg.SansDetail, Erreurs24h: reg.Erreurs24h, Adresses: reg.Adresses,
		ChoixAdresses: choixAdressesTW(q)}
	c.rendre(q, "reglages-trafic-web", "Trafic web", "reglages", d)
}

// choixAdressesTW : réglage « Adresses des clients ».
func choixAdressesTW(q *req) [][2]string {
	return [][2]string{{traficweb.AdressesEntieres, q.T("entières")}, {traficweb.AdressesMasquees, q.T("masquées (192.0.2.x, IPv6 en /48)")},
		{traficweb.AdressesAucune, q.T("non gardées")}}
}

// --- Onglet « Trafic web » d'une machine -----------------------------------------------

// vueTraficWebMachine : onglet « Trafic web » (machine qui a des sources)
// et carte de l'onglet Réglages (exclure la machine).
type vueTraficWebMachine struct {
	ID                  int64
	Exclue, AgentAncien bool
	Sources             int // sources vues ces 5 dernières minutes
	// Onglet : dernière heure, filtrée sur la machine.
	Onglet    bool
	Kpis      []kpiTW
	Sites     []ligneSiteTW
	Lignes    []ligneSourceTW
	ACorriger int
	Vide      bool
	Erreur    string
	Lien      string // page Trafic web filtrée
	LienSrc   string // page Sources filtrée
}

// traficWebMachine : une requête (cache 20 s) et la lecture des réglages ;
// si la machine a des sources et n'est pas exclue, les lectures de la page
// Trafic web filtrée sur elle (dernière heure, mêmes caches de 20 s).
func (c *Console) traficWebMachine(ctx context.Context, q *req, m flotte.InfoMachine) *vueTraficWebMachine {
	reg, _ := traficweb.Lire(ctx, c.db)
	v := &vueTraficWebMachine{ID: m.ID, Exclue: reg.Exclue(m.ID), AgentAncien: !flotte.ACapacite(m.Capacites, protocole.CapaciteTraficWeb)}
	if es, err := c.instant(ctx, `count(last_over_time(mirador_web_source_info{instance="`+echapperPromQL(m.Nom)+`"}[5m]))`, q.t); err == nil && len(es) > 0 {
		v.Sources = int(es[0].Valeur)
	}
	if v.Sources == 0 || v.Exclue {
		return v
	}
	filtre := url.Values{"machine": {m.Nom}, "periode": {"1h"}}
	d := c.donneesTraficWebV(q, filtre, false)
	v.Onglet, v.Kpis, v.Sites, v.Vide, v.Erreur = true, d.Kpis, d.Sites, d.Vide, d.Erreur
	v.Lien = lienTW(filtre, "", "")
	v.LienSrc = "/web-traffic/sources?machine=" + url.QueryEscape(m.Nom)
	v.Lignes, _ = lignesSourcesTW(q, d.Sources, m.Nom, false)
	for _, l := range v.Lignes {
		if l.Suivi && etatsACorrigerTW[l.Etat] {
			v.ACorriger++
		}
	}
	return v
}
