// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"context"
	"net/url"
	"strconv"
	"strings"

	"mirador-stack/internal/server/notif"
)

// Compte limité à un site ou à un groupe (SPEC § 176, revue du 22/12
// § 285) : il ne voit ni les noms des autres machines, ni des liens vers des
// pages qui lui sont refusées.

// pagesLimite : pages ouvertes à ces comptes (routes « c.limite » en GET ;
// TestPagesLimite vérifie que la liste suit les routes). « * » : un nom.
var pagesLimite = []string{"/machines", "/machines/*", "/machines/*/detail/*", "/machines/*/live", "/data/chart",
	"/alerts", "/alerts/*", "/fragments/alerts", "/logs", "/data/log-histogram", "/logs/live", "/logs/stream", "/logs/export",
	"/account", "/account/oidc", cheminComparer, cheminCompteursMenu}

// pagesFermees : adresses fixes que « /machines/* » laisserait passer.
var pagesFermees = map[string]bool{"/machines/add": true, "/machines/msi": true}

// ouverteLimite : cette adresse de l'interface est-elle ouverte à un compte
// limité ?
func ouverteLimite(adresse string) bool {
	u, err := url.Parse(adresse)
	if err != nil || u.Path == "/" || strings.HasPrefix(u.Path, "/static/") {
		return err == nil
	}
	if pagesFermees[u.Path] {
		return false
	}
	morceaux := strings.Split(u.EscapedPath(), "/")
	for _, p := range pagesLimite {
		ps := strings.Split(p, "/")
		if len(ps) != len(morceaux) {
			continue
		}
		pareil := true
		for i := range ps {
			pareil = pareil && (ps[i] == morceaux[i] || ps[i] == "*" && morceaux[i] != "")
		}
		if pareil {
			return true
		}
	}
	return false
}

// fermerLiens : dans une page rendue pour un compte limité, un lien vers une
// page refusée devient du texte (onglets et boutons : cachés par la feuille
// de style). Un seul endroit, plutôt qu'une condition par lien dans les
// gabarits. Coût : une lecture de la page, pour ces comptes seulement.
func fermerLiens(page []byte) []byte {
	const debut = `href="`
	out := make([]byte, 0, len(page))
	for {
		i := bytes.Index(page, []byte(debut+"/"))
		if i < 0 {
			return append(out, page...)
		}
		fin := bytes.IndexByte(page[i+len(debut):], '"')
		if fin < 0 {
			return append(out, page...)
		}
		fin += i + len(debut)
		// Seulement les liens <a> : ni feuille de style ni icône.
		balise := page[max(0, bytes.LastIndexByte(page[:i], '<')):i]
		lien := bytes.HasPrefix(balise, []byte("<a ")) || bytes.HasPrefix(balise, []byte("<a\n"))
		if lien && !ouverteLimite(strings.ReplaceAll(string(page[i+len(debut):fin]), "&amp;", "&")) {
			out = append(append(out, page[:i]...), "data-ferme"...)
		} else {
			out = append(out, page[:fin+1]...)
		}
		page = page[fin+1:]
	}
}

// sitesInjoignables : sites muets en entier ; pour un compte limité, ses
// machines seulement (le bandeau écrit leurs noms).
func (c *Console) sitesInjoignables(ctx context.Context) []notif.SiteInjoignable {
	if c.opt.Aiguilleur == nil {
		return nil
	}
	tous := c.opt.Aiguilleur.SitesInjoignables()
	p := perimetreDe(ctx)
	if p == nil {
		return tous
	}
	var out []notif.SiteInjoignable
	for _, s := range tous {
		var ms []string
		for _, m := range s.Machines {
			if p.voit(m) {
				ms = append(ms, m)
			}
		}
		if len(ms) > 0 {
			s.Machines = ms
			out = append(out, s)
		}
	}
	return out
}

// sourdinePermise : raison d'une alerte tue, sans rien d'une machine hors du
// périmètre. Les débuts de phrase sont ceux de notif.Sourdine ; une raison
// qu'on ne connaît pas n'est pas montrée (SPEC § 316).
func (p *perimetreReq) sourdinePermise(raison string) string {
	if p == nil || raison == "" {
		return raison
	}
	if r, ok := strings.CutPrefix(raison, "dépendance : "); ok {
		if p.voit(strings.TrimSuffix(r, " en panne")) {
			return raison
		}
		return "dépendance : une autre machine en panne"
	}
	if strings.HasPrefix(raison, "inhibée par ") {
		i := strings.LastIndex(raison, "(")
		if i >= 0 && p.voit(strings.TrimSuffix(raison[i+1:], ")")) {
			return raison
		}
		return "inhibée par une autre alerte"
	}
	if reste, ok := strings.CutPrefix(raison, "maintenance "); ok { // « maintenance 3 (machine:pve1) »
		num, cible, _ := strings.Cut(reste, " (")
		cible = strings.TrimSuffix(cible, ")")
		if m, ok := strings.CutPrefix(cible, "machine:"); ok && p.voit(m) {
			return raison
		}
		// Site ou groupe : celui de la machine en alerte, que le compte voit.
		// Un sélecteur, lui, peut citer d'autres machines.
		if strings.HasPrefix(cible, "site:") || strings.HasPrefix(cible, "groupe:") {
			return raison
		}
		return "maintenance " + num
	}
	if _, err := strconv.Atoi(strings.TrimPrefix(raison, "silence ")); err == nil {
		return raison
	}
	if strings.HasPrefix(raison, "impactée par ") {
		return "impactée par une autre panne"
	}
	return "tue par un réglage"
}

// causePermise : « X en boucle → a, b en boucle aussi » cite des conteneurs
// et des sondes sans dire leur machine : pas montré à un compte limité.
func (p *perimetreReq) causePermise(texte string) string {
	if p != nil {
		return ""
	}
	return texte
}

// nomsDe : nom d'une machine et ses anciens noms (l'historique des alertes
// garde le nom du moment).
func (c *Console) nomsDe(nom string) []string {
	out := []string{nom}
	for ancien, actuel := range c.anciensNoms() {
		if actuel == nom && ancien != nom {
			out = append(out, ancien)
		}
	}
	return out
}

// nomActuel : nom d'aujourd'hui d'une machine renommée.
func nomActuel(anciens map[string]string, nom string) string {
	if n := anciens[nom]; n != "" {
		return n
	}
	return nom
}
