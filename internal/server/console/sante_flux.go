// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"sort"
	"strconv"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
)

// Page Santé : qui lit les flux bloqués (SPEC § 336). Les agents lisent les
// lignes du noyau (iptables, nftables), les collecteurs celles d'OPNsense
// (filterlog). La ligne « Flux bloqués » du serveur en est la somme.

// joursReguliers : un pare-feu qui a envoyé des blocages ce nombre de jours
// différents sur les 7 derniers, puis plus rien en 24 h, est signalé. Une
// machine rarement visée ne l'est donc jamais.
const joursReguliers = 3

// ligneFluxAgents : machines avec agent qui journalisent leurs blocages.
func (c *Console) ligneFluxAgents(ctx context.Context, agents []flotte.InfoMachine, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "mur", Nom: "Flux bloqués (iptables, nftables)", Sous: "aucune machine ne journalise ses blocages",
		Lien: "/blocked-flows?vue=reseau#sources", LienTexte: "Voir", Zone: "lan"}
	if c.opt.Flux == nil || c.opt.Flux.Entrants == nil || c.opt.Flux.Sortants == nil {
		return l
	}
	entrants, err := c.opt.Flux.Entrants.Vus(ctx, t)
	if err != nil {
		return illisible(l)
	}
	sortants, err := c.opt.Flux.Sortants.Vus(ctx, t)
	if err != nil {
		return illisible(l)
	}
	regles := c.parEtiquette(ctx, `max by (instance) (last_over_time(node_firewall_log_rules[1h]))`, t, "instance")
	envoient, blocages, sansRegle, actives := 0, 0, 0, 0
	var arretes []string
	for _, m := range agents {
		if c.reglagePareFeu(m.Nom).Lecture == fluxbloques.LectureNon {
			continue
		}
		e, s := entrants[m.Nom], sortants[m.Nom]
		dernier := e.Derniere
		for _, d := range []time.Time{s.Derniere, c.opt.Flux.Entrants.DernierDe(m.Nom), c.opt.Flux.Sortants.DernierDe(m.Nom)} {
			if d.After(dernier) {
				dernier = d
			}
		}
		n, releve := regles[m.Nom]
		if n > 0 || !dernier.IsZero() {
			actives++
		}
		blocages += e.N24h + s.N24h
		switch enLigne := t.Sub(time.Unix(m.VuLe, 0)) <= delaiMuette; {
		case !dernier.IsZero() && t.Sub(dernier) < 25*time.Hour: // heure entière : jusqu'à 1 h de plus
			envoient++
		case enLigne && max(e.Jours, s.Jours) >= joursReguliers:
			arretes = append(arretes, m.Nom) // une machine muette est déjà signalée par la ligne « Agents »
		case releve && n == 0:
			sansRegle++
		}
	}
	if actives == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", "lignes du noyau, lues par l'agent dans le journal"
	if sansRegle > 0 {
		l.Sous += " · " + accorderTexte(strconv.Itoa(sansRegle)+" machine(s) sans règle de journalisation")
	}
	if len(arretes) > 0 {
		sort.Strings(arretes)
		l.Etat, l.Alerte = "attention", "plus aucun blocage reçu depuis 24 h : "+resumeNoms(arretes)
	}
	l.Chiffres = []chiffreSante{{strconv.Itoa(envoient), "machines 24 h"}, {nombreCourt(float64(blocages)), "blocages 24 h"}}
	return l
}

// ligneScriptBlocage : mirador-blocage, le script qui met à jour la liste de
// blocage dans nftables sur chaque VPS. Connu par ses lectures : mirador ne
// l'installe pas et ne lui parle jamais.
func (c *Console) ligneScriptBlocage(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "telechargement", Nom: "mirador-blocage (liste de blocage)", Sous: "script pas installé",
		Lien: "/blocked-flows?vue=blocage", LienTexte: "Voir", Zone: "lan"}
	if !c.lireBlocage(ctx).Actif {
		l.Sous = "liste de blocage pas publiée"
		return l
	}
	var noms, retards, anciens []string
	paquets, vieille := 0, t.Unix()
	for _, x := range c.lecteursVus(ctx, nil, t) {
		if !x.Script || x.Essai && x.Nom == "" { // curl lancé une fois à la main
			continue
		}
		nom := premierTexte(x.Nom, x.IP)
		noms = append(noms, nom)
		paquets, vieille = paquets+x.Paquets, min(vieille, x.Le)
		switch {
		case x.Retard:
			retards = append(retards, nom)
		case x.Ancien:
			anciens = append(anciens, nom)
		}
	}
	if len(noms) == 0 {
		return l
	}
	sort.Strings(noms)
	sort.Strings(retards)
	sort.Strings(anciens)
	l.Etat, l.Root = "ok", true
	l.RootAide = "Tourne en root toutes les 15 min : lit la liste, puis remplace sa table nftables, rien d'autre"
	l.Sous = "met à jour nftables toutes les 15 min · " + resumeNoms(noms)
	switch {
	case len(retards) > 0:
		l.Etat, l.Alerte = "attention", "liste plus mise à jour sur : "+resumeNoms(retards)
	case len(anciens) > 0:
		l.Etat, l.Alerte = "attention", "script trop vieux, à réinstaller sur : "+resumeNoms(anciens)
	}
	l.Chiffres = []chiffreSante{{strconv.Itoa(len(noms)-len(retards)) + " / " + strconv.Itoa(len(noms)), "liste à jour"},
		{dureeLisible(t.Sub(time.Unix(vieille, 0))), "lecture la plus ancienne"},
		{nombreCourt(float64(paquets)), "bloqués par la liste 7 j"}}
	return l
}

// ligneFluxCollecteur : blocages d'OPNsense comptés par ce collecteur.
func (c *Console) ligneFluxCollecteur(ctx context.Context, m flotte.InfoMachine, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "mur", Nom: "Flux bloqués (OPNsense)", Sous: "aucune ligne filterlog reçue",
		Lien: "/machines/" + url.PathEscape(m.Nom) + "#syslog", LienTexte: "Voir"}
	inst := `{instance=` + strconv.Quote(m.Nom) + `}`
	nb := func(serie, periode string) float64 {
		v, _ := c.une(ctx, `sum(increase(`+serie+periode+`))`, t)
		return v
	}
	const compte, filterlog = "mirador_collecteur_flux_bloques_total", "mirador_collecteur_syslog_refus_total"
	jour := nb(compte+inst, `[24h]`)
	switch {
	case jour >= 1:
		l.Etat, l.Sous = "ok", "lignes filterlog, comptées par le collecteur"
		l.Chiffres = []chiffreSante{{nombreCourt(nb(compte+inst, `[1h]`)), "blocages 1 h"}, {nombreCourt(jour), "blocages 24 h"}}
		if p := nb("mirador_collecteur_flux_bloques_perdus_total"+inst, `[24h]`); p >= 1 {
			l.Chiffres = append(l.Chiffres, chiffreSante{nombreCourt(p), "pas comptés 24 h"})
		}
	case nb(filterlog+`{instance=`+strconv.Quote(m.Nom)+`, motif="filterlog"}`, `[24h]`) >= 1:
		l.Etat, l.Sous = "ok", "lignes filterlog reçues, aucun blocage venu d'Internet en 24 h"
	case t.Sub(time.Unix(m.VuLe, 0)) <= delaiMuette:
		for _, decalage := range []string{"1d", "2d", "3d"} {
			if nb(compte+inst, `[24h] offset `+decalage) < 1 {
				return l
			}
		}
		l.Etat, l.Alerte, l.Sous = "attention", "plus aucune ligne filterlog reçue depuis 24 h", "vérifier l'envoi syslog d'OPNsense vers le collecteur"
	}
	return l
}
