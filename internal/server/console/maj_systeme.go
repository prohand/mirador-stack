// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/paquets"
)

// Onglet « Mises à jour système » de Machines (demande du 17/12, maquette
// validée le 17/12, SPEC § 233) : les paquets en attente de tout le parc,
// par machine ou par paquet, avec depuis quand ils attendent.
//
// Tout vient de ce que l'agent envoie déjà (simulation apt / dnf / zypper,
// rien n'est installé) ; la date « en attente depuis » est notée par le
// serveur (internal/server/paquets). Mirador n'installe jamais rien : la
// page donne la commande à lancer sur la machine.
//
// Coût : 6 requêtes « une valeur par machine » (gardées dans le cache de
// requêtes) ; la liste complète des paquets n'est lue que pour la vue Par
// paquet, une recherche, ou la machine ouverte (filtrée sur elle).

const (
	exprMajNouveaux = `max by (instance) (last_over_time(apt_upgrades_new_pending[3h]))`
	exprMajCalcule  = `max by (instance) (last_over_time(apt_upgrades_calcule_le[3h]))`
	exprMajEchec    = `max by (instance, raison) (last_over_time(mirador_agent_mises_a_jour_echec[10m]))`
	exprMajListe    = `max by (instance, package, from, to, security) (last_over_time(apt_upgrade_package%s[10m]))`
)

// Attente au-delà de laquelle une mise à jour de sécurité est montrée en
// orange (« 12 j » : à regarder).
const attenteLongue = 7 * 24 * time.Hour

// maxGroupesPaquets : lignes de la vue Par paquet avant « tout afficher »
// (les paquets de sécurité sont toujours tous montrés).
const maxGroupesPaquets = 50

// Filtres de la vue Par machine.
const (
	filtreMajSecurite    = "securite"
	filtreMajNormales    = "normales"
	filtreMajRedemarrage = "redemarrage"
	filtreMajAJour       = "ajour"
	filtreMajEchec       = "echec"
)

// paquetMajSys : un paquet d'une machine.
type paquetMajSys struct {
	Nom, Avant, Apres string
	Securite          bool
	Depuis            string // « 12 j », « 7 j ou plus », vide : pas encore noté
	Long              bool   // sécurité en attente depuis plus de 7 jours
}

// ligneMajSys : une machine (vue Par machine).
type ligneMajSys struct {
	Nom, Site, Groupe          string
	Securite, Normaux, Nouveau int
	Redemarrage                bool
	CalculeLe                  int64  // dernier calcul réussi (s Unix), 0 : inconnu
	Echec                      string // motif du dernier calcul raté
	Releve                     bool   // la machine envoie ses mises à jour
	// Machine ouverte (?machine=…) : ses paquets, les nouveaux à part, la
	// commande à lancer.
	Ouverte           bool
	Paquets, Ajouts   []paquetMajSys
	Commande, IDCmd   string
	Tronquee          bool
	LienOuvrir, Ancre string
}

// Total : paquets à mettre à jour (sécurité comprise).
func (l ligneMajSys) Total() int { return l.Securite + l.Normaux }

// machinePaquet : une machine d'un paquet (vue Par paquet).
type machinePaquet struct {
	Nom, Avant, Depuis string
	Long, Redemarrage  bool
}

// groupePaquet : un paquet et une nouvelle version, sur une ou plusieurs
// machines (vue Par paquet).
type groupePaquet struct {
	Nom, Apres        string
	Securite          bool
	Machines          []machinePaquet
	NomsMachines      string // « proxy, vm-docker et 4 autres »
	ListeMachines     string // tous les noms, un par ligne (bouton « Copier »)
	Depuis            string
	Long              bool
	depuis            time.Time
	Ouvert            bool
	Commande, IDCmd   string
	LienOuvrir, Ancre string
}

// donneesMajSys : la page.
type donneesMajSys struct {
	Vue                      string // « » (par machine) ou « paquets »
	Filtre, Recherche        string
	Site, Groupe             string
	Listes                   ListesMachines
	Lignes                   []ligneMajSys
	Groupes                  []groupePaquet
	GroupesCaches            int // au-delà de maxGroupesPaquets
	ToutAfficher             bool
	NbGroupes, NbGroupesSecu int
	// Cases du haut (tout le parc visible, sans filtre).
	MachinesSecurite, PaquetsSecurite int
	MachinesNormales, PaquetsTotal    int
	Redemarrages                      int
	NomsRedemarrages                  string
	Releves, Listees, Agents, Echecs  int
	NomsEchecs                        string
	PlusAncienne                      string // « 12 j » : sécurité qui attend le plus
	PlusAncienneLongue                bool
	// Compteurs des filtres (avant la recherche).
	NbToutes, NbSecurite, NbNormales, NbRedemarrage, NbAJour, NbEchec int
	SansReleve                                                        int  // agents sans relevé
	Paquets                                                           bool // liste complète lue
	lien                                                              url.Values
}

// Lien : adresse de la page avec ces paramètres changés (valeur vide :
// paramètre retiré). Garde la vue, la recherche, le site et le groupe.
func (d donneesMajSys) Lien(kv ...string) string {
	v := url.Values{}
	for k, x := range d.lien {
		v[k] = x
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			v.Del(kv[i])
		} else {
			v.Set(kv[i], kv[i+1])
		}
	}
	if len(v) == 0 {
		return cheminMajSys
	}
	return cheminMajSys + "?" + v.Encode()
}

// cheminMajSys : adresse de l'onglet (« /machines/… » est réservé aux
// fiches des machines).
const cheminMajSys = "/system-updates"

// Gestionnaire de paquets deviné d'après les versions (l'agent ne le dit
// pas) : RPM (Red Hat, Rocky, Fedora…) → dnf ; openSUSE → zypper ; sinon
// apt. Ne sert qu'à écrire la commande proposée.
var (
	reVersionDNF    = regexp.MustCompile(`\.(el|fc|amzn|ol)[0-9]`)
	reVersionZypper = regexp.MustCompile(`[.-](lp|sle)[0-9]|-150[0-9]00\.`)
)

func gestionnaireDe(versions ...string) string {
	for _, v := range versions {
		switch {
		case reVersionDNF.MatchString(v):
			return "dnf"
		case reVersionZypper.MatchString(v):
			return "zypper"
		}
	}
	return "apt"
}

// commandeMachine : mise à jour complète d'une machine.
func commandeMachine(g string) string {
	switch g {
	case "dnf":
		return "sudo dnf upgrade"
	case "zypper":
		return "sudo zypper update"
	}
	return "sudo apt update && sudo apt upgrade"
}

// commandePaquet : mise à jour d'un seul paquet (nom venu de la machine :
// gardé seulement s'il n'a que des caractères de nom de paquet).
var reNomPaquet = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_:~-]*$`)

func commandePaquet(g, nom string) string {
	if !reNomPaquet.MatchString(nom) {
		return ""
	}
	switch g {
	case "dnf":
		return "sudo dnf upgrade " + nom
	case "zypper":
		return "sudo zypper update " + nom
	}
	return "sudo apt update && sudo apt install --only-upgrade " + nom
}

// texteAttente : « 12 j », « 7 j ou plus » (déjà là au début de
// l'historique lu), vide si la date n'est pas encore notée.
func texteAttente(l i18n.Langue, a paquets.Attente, ok bool, t time.Time) (texte string, long bool) {
	if !ok {
		return "", false
	}
	d := t.Sub(a.Depuis)
	if d < time.Minute {
		d = time.Minute
	}
	long = a.Securite && d >= attenteLongue
	if a.AuMoins {
		return i18n.Tf(l, "%s ou plus", i18n.Valeur(l, dureeLisible(d.Truncate(24*time.Hour)))), long
	}
	if d >= 48*time.Hour {
		d = d.Truncate(24 * time.Hour)
	} else {
		d = d.Truncate(time.Minute)
	}
	return i18n.Valeur(l, dureeLisible(d)), long
}

// pageMajSysteme : GET /system-updates.
func (c *Console) pageMajSysteme(q *req) {
	d := c.donneesMajSysteme(q)
	c.rendre(q, "maj-systeme", "Mises à jour système", "machines", d)
}

func (c *Console) donneesMajSysteme(q *req) donneesMajSys {
	ctx := q.r.Context()
	p := q.r.URL.Query()
	d := donneesMajSys{Recherche: strings.TrimSpace(p.Get("q")), Site: p.Get("site"), Groupe: p.Get("groupe"),
		Listes: c.lireListes(ctx), ToutAfficher: p.Get("tout") == "1"}
	if len(d.Recherche) > 63 {
		d.Recherche = d.Recherche[:63]
	}
	if p.Get("vue") == "paquets" {
		d.Vue = "paquets"
	}
	filtre := p.Get("filtre")
	if d.Vue == "paquets" {
		if filtre == filtreMajSecurite || filtre == filtreMajNormales {
			d.Filtre = filtre
		}
	} else if filtre == filtreMajSecurite || filtre == filtreMajNormales || filtre == filtreMajRedemarrage ||
		filtre == filtreMajAJour || filtre == filtreMajEchec {
		d.Filtre = filtre
	}
	d.lien = url.Values{}
	for k, v := range map[string]string{"vue": d.Vue, "q": d.Recherche, "site": d.Site, "groupe": d.Groupe} {
		if v != "" {
			d.lien.Set(k, v)
		}
	}

	ms, err := c.machines(ctx)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	valeurs := func(expr string) map[string]float64 {
		out := map[string]float64{}
		if ech, err := c.instantParc(ctx, expr, q.t); err == nil {
			for _, e := range ech {
				out[e.Etiquettes.Get("instance")] = e.Valeur
			}
		}
		return out
	}
	nb, secu, nouv := valeurs(exprPaquets), valeurs(exprPaquetsSecurite), valeurs(exprMajNouveaux)
	redem, calcule := valeurs(exprRedemarrage), valeurs(exprMajCalcule)
	echecs := map[string]string{}
	if ech, err := c.instantParc(ctx, exprMajEchec, q.t); err == nil {
		for _, e := range ech {
			echecs[e.Etiquettes.Get("instance")] = e.Etiquettes.Get("raison")
		}
	}

	// Liste complète des paquets : vue Par paquet ou recherche. Sinon,
	// seulement ceux de la machine ouverte.
	ouverte := p.Get("machine")
	d.Paquets = d.Vue == "paquets" || d.Recherche != ""
	// Liste complète : lue par lots de 10 machines (200 paquets au plus
	// chacune), le lecteur refusant plus de 2 000 séries par requête.
	var exprs []string
	if d.Paquets {
		var agents []string
		for _, m := range ms {
			if m.Statut == "approuvee" && m.Type == "agent" {
				agents = append(agents, m.Nom)
			}
		}
		for _, sel := range paquets.Lots(agents, paquets.MachinesParLot) {
			exprs = append(exprs, fmt.Sprintf(exprMajListe, sel))
		}
	} else if ouverte != "" && reValeurVariable.MatchString(ouverte) && !strings.ContainsAny(ouverte, `"\`) {
		exprs = []string{fmt.Sprintf(exprMajListe, `{instance="`+ouverte+`"}`)}
	}
	liste := map[string][]paquetMajSys{}
	for _, expr := range exprs {
		if ech, err := c.instant(ctx, expr, q.t); err == nil {
			for _, e := range ech {
				m := e.Etiquettes.Get("instance")
				liste[m] = append(liste[m], paquetMajSys{Nom: e.Etiquettes.Get("package"), Avant: e.Etiquettes.Get("from"),
					Apres: e.Etiquettes.Get("to"), Securite: e.Etiquettes.Get("security") == "1"})
			}
		}
	}

	var visibles, nomsRedem, nomsEchecs []string
	recherche := strings.ToLower(d.Recherche)
	for _, m := range ms {
		if m.Statut != "approuvee" || m.Type != "agent" {
			continue // collecteurs : pas de paquets relevés
		}
		_, aNb := nb[m.Nom]
		if m.Version == "" && !aNb {
			continue // équipement sans agent : rien à relever
		}
		d.Agents++
		l := ligneMajSys{Nom: m.Nom, Site: m.Site, Groupe: m.Groupe, Securite: int(secu[m.Nom]), Nouveau: int(nouv[m.Nom]),
			Redemarrage: redem[m.Nom] == 1, CalculeLe: int64(calcule[m.Nom]), Echec: echecs[m.Nom], Releve: aNb}
		l.Normaux = max(int(nb[m.Nom])-l.Securite, 0)
		if !l.Releve && l.Echec == "" {
			d.SansReleve++
			continue
		}
		visibles = append(visibles, m.Nom)
		// Cases et compteurs : tout le parc visible.
		d.Listees++
		if l.Releve && l.Echec == "" {
			d.Releves++
		}
		if l.Echec != "" {
			d.Echecs++
			nomsEchecs = append(nomsEchecs, m.Nom)
		}
		if l.Securite > 0 {
			d.MachinesSecurite++
			d.PaquetsSecurite += l.Securite
		}
		if l.Total() > 0 {
			d.MachinesNormales += b2i(l.Normaux > 0)
			d.PaquetsTotal += l.Total()
		}
		if l.Redemarrage {
			d.Redemarrages++
			nomsRedem = append(nomsRedem, m.Nom)
		}
		if (d.Site != "" && m.Site != d.Site) || (d.Groupe != "" && m.Groupe != d.Groupe) {
			continue
		}
		d.NbToutes++
		d.NbSecurite += b2i(l.Securite > 0)
		d.NbNormales += b2i(l.Securite == 0 && l.Normaux > 0)
		d.NbRedemarrage += b2i(l.Redemarrage)
		d.NbAJour += b2i(l.Releve && l.Total() == 0 && l.Nouveau == 0)
		d.NbEchec += b2i(l.Echec != "")
		if recherche != "" && !strings.Contains(strings.ToLower(m.Nom), recherche) && !contientPaquet(liste[m.Nom], recherche) {
			continue
		}
		d.Lignes = append(d.Lignes, l)
	}
	d.NomsRedemarrages = resumeNomsL(q.l, nomsRedem)
	d.NomsEchecs = resumeNomsL(q.l, nomsEchecs)
	if a, ok, err := paquets.PlusAncienneSecurite(ctx, c.db, visibles); err == nil && ok {
		a.Securite = true
		d.PlusAncienne, d.PlusAncienneLongue = texteAttente(q.l, a, true, q.t)
	}

	// Dates notées : de la machine ouverte, ou de tout le parc (vue Par paquet).
	var attentes map[paquets.Cle]paquets.Attente
	switch {
	case d.Vue == "paquets":
		attentes, _ = paquets.Lire(ctx, c.db, "")
	case ouverte != "":
		attentes, _ = paquets.Lire(ctx, c.db, ouverte)
	}
	if d.Vue == "paquets" {
		c.groupesPaquets(q, &d, liste, attentes, redem, ouvertGroupe(p.Get("paquet")))
		return d
	}

	// Vue Par machine : filtre, tri (sécurité, redémarrage, nombre), machine ouverte.
	garder := d.Lignes[:0]
	for _, l := range d.Lignes {
		switch d.Filtre {
		case filtreMajSecurite:
			if l.Securite == 0 {
				continue
			}
		case filtreMajNormales:
			if l.Securite > 0 || l.Normaux == 0 {
				continue
			}
		case filtreMajRedemarrage:
			if !l.Redemarrage {
				continue
			}
		case filtreMajAJour:
			if !l.Releve || l.Total() > 0 || l.Nouveau > 0 {
				continue
			}
		case filtreMajEchec:
			if l.Echec == "" {
				continue
			}
		}
		garder = append(garder, l)
	}
	d.Lignes = garder
	sort.SliceStable(d.Lignes, func(i, j int) bool {
		a, b := d.Lignes[i], d.Lignes[j]
		if (a.Securite > 0) != (b.Securite > 0) {
			return a.Securite > 0
		}
		if a.Securite != b.Securite {
			return a.Securite > b.Securite
		}
		if a.Redemarrage != b.Redemarrage {
			return a.Redemarrage
		}
		if a.Total() != b.Total() {
			return a.Total() > b.Total()
		}
		return a.Nom < b.Nom
	})
	for i := range d.Lignes {
		l := &d.Lignes[i]
		l.Ancre = "m-" + ancreMajSys(l.Nom)
		l.LienOuvrir = d.Lien("filtre", d.Filtre, "machine", l.Nom) + "#" + l.Ancre
		if l.Nom != ouverte {
			continue
		}
		l.Ouverte = true
		l.LienOuvrir = d.Lien("filtre", d.Filtre) + "#" + l.Ancre
		var versions []string
		for _, pk := range liste[l.Nom] {
			a, ok := attentes[paquets.Cle{Machine: l.Nom, Paquet: pk.Nom, Avant: pk.Avant}]
			a.Securite = pk.Securite
			pk.Depuis, pk.Long = texteAttente(q.l, a, ok, q.t)
			versions = append(versions, pk.Apres)
			if pk.Avant == "" {
				l.Ajouts = append(l.Ajouts, pk)
			} else {
				l.Paquets = append(l.Paquets, pk)
			}
		}
		trierPaquets(l.Paquets)
		trierPaquets(l.Ajouts)
		l.Commande, l.IDCmd = commandeMachine(gestionnaireDe(versions...)), "cmd-"+ancreMajSys(l.Nom)
		l.Tronquee = len(liste[l.Nom]) >= maxPaquetsAgent && l.Total() > len(l.Paquets)
	}
	return d
}

// groupesPaquets : vue Par paquet. Un groupe = un nom et une nouvelle
// version ; sécurité d'abord, puis le nombre de machines.
func (c *Console) groupesPaquets(q *req, d *donneesMajSys, liste map[string][]paquetMajSys,
	attentes map[paquets.Cle]paquets.Attente, redem map[string]float64, ouvert [2]string) {
	garde := map[string]bool{}
	for _, l := range d.Lignes {
		garde[l.Nom] = true
	}
	recherche := strings.ToLower(d.Recherche)
	parCle := map[[2]string]*groupePaquet{}
	for m, ps := range liste {
		if !garde[m] {
			continue
		}
		for _, pk := range ps {
			// Recherche : sur le nom du paquet ou de la machine.
			if recherche != "" && !strings.Contains(strings.ToLower(pk.Nom), recherche) && !strings.Contains(strings.ToLower(m), recherche) {
				continue
			}
			k := [2]string{pk.Nom, pk.Apres}
			g := parCle[k]
			if g == nil {
				g = &groupePaquet{Nom: pk.Nom, Apres: pk.Apres}
				parCle[k] = g
			}
			g.Securite = g.Securite || pk.Securite
			a, ok := attentes[paquets.Cle{Machine: m, Paquet: pk.Nom, Avant: pk.Avant}]
			a.Securite = pk.Securite
			mp := machinePaquet{Nom: m, Avant: pk.Avant, Redemarrage: redem[m] == 1}
			mp.Depuis, mp.Long = texteAttente(q.l, a, ok, q.t)
			if ok && (g.depuis.IsZero() || a.Depuis.Before(g.depuis)) {
				g.depuis = a.Depuis
				g.Depuis, g.Long = mp.Depuis, mp.Long
			}
			g.Machines = append(g.Machines, mp)
		}
	}
	for _, g := range parCle {
		if d.Filtre == filtreMajSecurite && !g.Securite || d.Filtre == filtreMajNormales && g.Securite {
			continue
		}
		d.Groupes = append(d.Groupes, *g)
	}
	for _, g := range parCle {
		d.NbGroupes++
		d.NbGroupesSecu += b2i(g.Securite)
	}
	sort.Slice(d.Groupes, func(i, j int) bool {
		a, b := d.Groupes[i], d.Groupes[j]
		if a.Securite != b.Securite {
			return a.Securite
		}
		if len(a.Machines) != len(b.Machines) {
			return len(a.Machines) > len(b.Machines)
		}
		if a.Nom != b.Nom {
			return a.Nom < b.Nom
		}
		return a.Apres < b.Apres
	})
	// Au-delà de 50 lignes : les paquets normaux restants sont repliés
	// (« tout afficher ») ; la sécurité est toujours toute montrée.
	if !d.ToutAfficher && len(d.Groupes) > maxGroupesPaquets {
		n := max(maxGroupesPaquets, d.NbGroupesSecu)
		if n < len(d.Groupes) {
			d.GroupesCaches = len(d.Groupes) - n
			d.Groupes = d.Groupes[:n]
		}
	}
	for i := range d.Groupes {
		g := &d.Groupes[i]
		sort.Slice(g.Machines, func(a, b int) bool { return g.Machines[a].Nom < g.Machines[b].Nom })
		noms := make([]string, len(g.Machines))
		for j, m := range g.Machines {
			noms[j] = m.Nom
		}
		g.NomsMachines = resumeVirgules(q.l, noms)
		g.ListeMachines = strings.Join(noms, "\n")
		g.Ancre = "p-" + ancreMajSys(g.Nom+"-"+g.Apres)
		cle := g.Nom + "|" + g.Apres
		g.LienOuvrir = d.Lien("filtre", d.Filtre, "tout", tout01(d.ToutAfficher), "paquet", cle) + "#" + g.Ancre
		if g.Nom == ouvert[0] && g.Apres == ouvert[1] {
			g.Ouvert = true
			g.LienOuvrir = d.Lien("filtre", d.Filtre, "tout", tout01(d.ToutAfficher)) + "#" + g.Ancre
			g.Commande, g.IDCmd = commandePaquet(gestionnaireDe(g.Apres), g.Nom), "cmd-"+ancreMajSys(g.Nom+"-"+g.Apres)
		}
	}
}

// ouvertGroupe : « openssl|3.0.17 » → nom, version.
func ouvertGroupe(s string) [2]string {
	nom, version, _ := strings.Cut(s, "|")
	return [2]string{nom, version}
}

func tout01(b bool) string {
	if b {
		return "1"
	}
	return ""
}

// trierPaquets : sécurité d'abord, puis par nom.
func trierPaquets(ps []paquetMajSys) {
	sort.Slice(ps, func(a, b int) bool {
		if ps[a].Securite != ps[b].Securite {
			return ps[a].Securite
		}
		return ps[a].Nom < ps[b].Nom
	})
}

// contientPaquet : un paquet de la liste contient le texte cherché.
func contientPaquet(ps []paquetMajSys, texte string) bool {
	for _, p := range ps {
		if strings.Contains(strings.ToLower(p.Nom), texte) {
			return true
		}
	}
	return false
}

// resumeVirgules : « proxy, vm-docker, pve1 et 4 autres ».
func resumeVirgules(l i18n.Langue, noms []string) string {
	if len(noms) <= 4 {
		return strings.Join(noms, ", ")
	}
	return i18n.Tf(l, "%s et %d autres", strings.Join(noms[:3], ", "), len(noms)-3)
}

// ancreMajSys : identifiant HTML sûr tiré d'un nom (lettres, chiffres, tirets).
func ancreMajSys(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nbMachinesSecurite : pastille de l'onglet (machines à paquets de
// sécurité, périmètre du compte). Même requête que la page Machines
// (gardée dans le cache de requêtes).
func (c *Console) nbMachinesSecurite(ctx context.Context, t time.Time) int {
	ech, err := c.instantParc(ctx, exprPaquetsSecurite, t)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ech {
		if e.Valeur > 0 {
			n++
		}
	}
	return n
}
