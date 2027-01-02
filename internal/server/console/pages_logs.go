// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"mirador-stack/internal/motif"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/stockage/journaux"
)

// Page « Logs » (SPEC § 18.5). Le contenu des logs vient des machines : il
// est TOUJOURS affiché comme du texte (html/template échappe tout, la CSP
// interdit les scripts en ligne). Recherche bornée par le moteur (31 j,
// 10 000 lignes, 10 s) et ici : 3 recherches en même temps au plus.

func (c *Console) routesLogs() {
	c.mux.HandleFunc("GET /logs", c.limite(avecPlace(c.placesPages, c.pageLogs)))
	c.mux.HandleFunc("GET /logs/live", c.limite(avecPlace(c.placesPages, c.logsDirect)))
	c.mux.HandleFunc("GET /logs/stream", c.limite(c.logsFlux)) // logs en direct poussés (SPEC § 99)
	c.mux.HandleFunc("GET /data/log-histogram", c.limite(avecPlace(c.placesPages, c.histogrammeLogs)))
	c.mux.HandleFunc("GET /logs/export", c.limite(avecPlace(c.placesExport, c.logsExport)))
	c.mux.HandleFunc("POST /logs/searches", c.limite(c.postRechercheLogs))
	c.mux.HandleFunc("GET /logs/alerts", c.admin(c.pageAlertesLogs)) // SPEC § 354
	c.mux.HandleFunc("POST /logs/alerts", c.admin(c.postAlertesLogs))
}

// champsLogs : filtres exacts proposés (étiquettes des lignes).
var champsLogs = []struct{ Nom, Titre string }{
	{"host", "Machine"}, {"job", "Source"}, {"level", "Niveau"}, {"unit", "Unité"}, {"container", "Conteneur"},
	{"site", "Site"}, {"env", "Type"}, {"groupe", "Groupe"},
}

var reValeurChamp = motif.Doit(`^[\p{L}\p{N} ._:/@+-]+$`, 1, 200)

// champLog : un filtre ; Choix = valeurs proposées dans la liste (la
// valeur actuelle y est toujours).
type champLog struct {
	Nom, Titre, Valeur string
	Choix              []string
}

// niveauxSyslog : niveaux standard, toujours proposés.
var niveauxSyslog = []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}

// choixLogs : valeurs proposées pour chaque filtre (SPEC § 18.5, demande du
// 14/11) : machines, sites, types et groupes de la base ; source, niveau,
// unité et conteneur vus dans les lignes reçues depuis le démarrage.
func (c *Console) choixLogs(ctx context.Context, machines []string) map[string][]string {
	l := c.lireListes(ctx)
	out := map[string][]string{"host": machines, "site": l.Sites, "env": l.Types, "groupe": l.Groupes}
	// Compte limité (SPEC § 176) : ni les autres sites ou groupes, ni les
	// valeurs vues sur tout le parc (unités, conteneurs…).
	limite := perimetreDe(ctx) != nil
	if limite {
		out = map[string][]string{"host": machines}
		out[perimetreDe(ctx).p.Sorte] = perimetreDe(ctx).p.Valeurs
	}
	if c.opt.Logs != nil && !limite {
		for _, ch := range journaux.ChampsListes {
			out[ch] = c.opt.Logs.ValeursVues(ch)
		}
	}
	vu := map[string]bool{}
	for _, v := range out["level"] {
		vu[v] = true
	}
	for _, n := range niveauxSyslog {
		if !vu[n] {
			out["level"] = append(out["level"], n)
		}
	}
	return out
}

// avecValeur : la liste, plus la valeur actuelle si elle n'y est pas.
func avecValeur(choix []string, v string) []string {
	if v == "" {
		return choix
	}
	for _, c := range choix {
		if c == v {
			return choix
		}
	}
	return append([]string{v}, choix...)
}

var periodesLogs = []string{"15m", "1h", "6h", "24h", "7d", "30d"}

// chercherLogs : 3 recherches à la fois au plus (chacune peut lire beaucoup
// de blocs) ; une troisième attend jusqu'à 5 s puis renonce.
func (c *Console) chercherLogs(ctx context.Context, r journaux.Requete) (journaux.Resultat, error) {
	return c.chercherLogsOctets(ctx, r, octetsPage)
}

// Mémoire des lignes d'une recherche (SPEC § 305). Au-delà, les plus
// anciennes sont laissées de côté et la page dit qu'il y en a d'autres.
const (
	octetsPage   = 8 << 20  // page : 2 000 lignes de 4 Kio
	octetsExport = 16 << 20 // export : 10 000 lignes de 1,6 Kio
	octetsDirect = 1 << 20  // mode direct : 200 lignes de 5 Kio
)

// preparerRecherche : prend une place de recherche et adapte la requête au
// périmètre du compte et aux machines renommées. liberer est à appeler à la fin,
// même en cas d'erreur ; vide : rien à voir pour ce compte.
func (c *Console) preparerRecherche(ctx context.Context, r journaux.Requete) (_ journaux.Requete, anciens map[string]string, liberer func(), vide bool, _ error) {
	var fins []func()
	liberer = func() {
		for _, f := range fins {
			f()
		}
	}
	if compte := alertes.CompteDe(ctx); compte != 0 { // 2 au plus par compte (SPEC § 317)
		rendre, ok := c.placesRecherche.prendre(ctx, compte, attentePlace)
		if !ok {
			return r, nil, liberer, false, errors.New("serveur occupé par d'autres recherches : réessayer")
		}
		fins = append(fins, rendre)
	}
	select {
	case c.recherches <- struct{}{}:
	case <-time.After(5 * time.Second):
		return r, nil, liberer, false, errors.New("serveur occupé par d'autres recherches : réessayer")
	case <-ctx.Done():
		return r, nil, liberer, false, ctx.Err()
	}
	fins = append(fins, func() { <-c.recherches })
	// Compte limité (SPEC § 176) : seulement les lignes des machines de son
	// périmètre (et de leurs anciens noms), quelle que soit la recherche.
	if p := perimetreDe(ctx); p != nil {
		var ok bool
		if r, ok = c.requetePerimetre(r, p); !ok {
			return r, nil, liberer, true, nil
		}
	}
	// Machines renommées : l'historique de l'ancien nom est rattaché au
	// nouveau (filtre élargi, nom affiché remplacé ; SPEC § 18.23).
	anciens = c.anciensNoms()
	if h := r.Champs["host"]; h != "" && len(anciens) > 0 {
		for vieux, actuel := range anciens {
			if actuel == h {
				if r.Variantes == nil {
					r.Variantes = map[string][]string{}
				}
				r.Variantes["host"] = append(r.Variantes["host"], vieux)
			}
		}
	}
	// Machine exclue : ses lignes d'avant le renommage aussi (revue du 02/01).
	if exclus := r.Exclus["host"]; len(exclus) > 0 && len(anciens) > 0 {
		exclus = slices.Clone(exclus)
		for vieux, actuel := range anciens {
			if slices.Contains(r.Exclus["host"], actuel) {
				exclus = append(exclus, vieux)
			}
		}
		r.Exclus = maps.Clone(r.Exclus) // celle de l'appelant ne change pas
		r.Exclus["host"] = exclus
	}
	return r, anciens, liberer, false, nil
}

// compterLogs : lignes par tranche sur toute la période, sans les garder
// (histogramme de la page Logs, SPEC § 334).
func (c *Console) compterLogs(ctx context.Context, r journaux.Requete) (journaux.Comptage, error) {
	r, _, liberer, vide, err := c.preparerRecherche(ctx, r)
	defer liberer()
	if err != nil || vide {
		return journaux.Comptage{Tranches: make([][3]int, histoBarres), Depuis: r.Debut, Complet: true}, err
	}
	lim := journaux.LimitesRechercheDefaut()
	lim.Duree = dureeComptage
	return c.opt.Logs.Compter(ctx, r, lim, histoBarres, rangNiveau)
}

// dureeComptage : temps de calcul au plus (0,45 s mesuré pour 1,4 million de lignes).
const dureeComptage = 3 * time.Second

// chercherLogsOctets : chercherLogs avec sa propre limite de mémoire.
func (c *Console) chercherLogsOctets(ctx context.Context, r journaux.Requete, octets int) (journaux.Resultat, error) {
	r, anciens, liberer, vide, err := c.preparerRecherche(ctx, r)
	defer liberer()
	if err != nil || vide {
		return journaux.Resultat{}, err
	}
	lim := journaux.LimitesRechercheDefaut()
	lim.MaxOctets = octets
	res, err := c.opt.Logs.Chercher(ctx, r, lim)
	if len(anciens) > 0 {
		for i := range res.Lignes {
			if actuel, ok := anciens[res.Lignes[i].Champs["host"]]; ok {
				ch := maps.Clone(res.Lignes[i].Champs)
				ch["host"] = actuel
				res.Lignes[i].Champs = ch
			}
		}
	}
	// Compte limité : pas le nom d'un collecteur hors de son périmètre
	// (page, direct et export, SPEC § 316).
	if p := perimetreDe(ctx); p != nil {
		for i := range res.Lignes {
			if col := res.Lignes[i].Champs["collecteur"]; col != "" && !p.voit(col) {
				ch := maps.Clone(res.Lignes[i].Champs)
				delete(ch, "collecteur")
				res.Lignes[i].Champs = ch
			}
		}
	}
	return res, err
}

// --- Flux entrants bloqués --------------------------------------------------------------
//
// Calculés depuis les lignes du noyau gardées (« … IN=eth0 OUT= … SRC=… »),
// avec les filtres du tableau Grafana actuel (SPEC § 4.8) : sans interfaces
// virtuelles, sans diffusion ni multidiffusion, sans 0.0.0.0 ni fe80:.
// Carte par pays : base GéoIP (Réglages › Interface), toujours affichée
// quand le réglage est coché, avec la raison si elle est vide.

// requetePerimetre : la recherche réduite aux machines du périmètre ; faux
// si elle ne peut rien trouver (machine demandée hors périmètre, périmètre
// vide). Les tables de la requête sont copiées (celles de l'appelant ne
// changent pas).
func (c *Console) requetePerimetre(r journaux.Requete, p *perimetreReq) (journaux.Requete, bool) {
	r.Depuis = p.coupuresVues()
	if h := r.Champs["host"]; h != "" {
		return r, p.voit(h)
	}
	if len(p.noms) == 0 {
		return r, false
	}
	r.Champs = maps.Clone(r.Champs)
	if r.Champs == nil {
		r.Champs = map[string]string{}
	}
	r.Variantes = maps.Clone(r.Variantes)
	if r.Variantes == nil {
		r.Variantes = map[string][]string{}
	}
	r.Champs["host"] = p.noms[0]
	autres := append([]string(nil), p.noms[1:]...)
	for vieux, actuel := range c.anciensNoms() {
		if p.voit(actuel) {
			autres = append(autres, vieux)
		}
	}
	r.Variantes["host"] = autres
	return r, true
}
