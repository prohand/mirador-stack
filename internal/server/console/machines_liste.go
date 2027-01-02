// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// Page Machines (SPEC § 36) : machines regroupées par site (ou par groupe,
// ou en simple liste), filtres et recherche lus dans l'adresse de la page
// (/machines?vue=groupe&filtre=problemes&q=web), problèmes en premier.
// Tout est calculé côté serveur : pas de JavaScript, rien en plus en base.

// Vues et filtres admis (toute autre valeur revient au choix par défaut).
var (
	vuesMachines = []string{"site", "groupe", "liste"}
	// « paquets » : machines à mettre à jour ; « securite » : celles qui ont
	// des paquets de sécurité (case du haut, pas de bouton, SPEC § 183.7).
	filtresMachines = []string{"", "problemes", "agents", "collecteurs", "paquets", "securite", "valider"}
)

// attenteVisibles : machines en attente montrées d'office ; au-delà, un
// lien « Voir les N autres ».
const attenteVisibles = 5

// filtresPage : choix lus dans l'adresse de la page.
type filtresPage struct {
	Vue, Filtre, Q string
	Site, Groupe   string // listes Site / Groupe de la barre (SPEC § 141)
}

// lireFiltresMachines : vue, filtre et recherche, ramenés aux valeurs admises.
func lireFiltresMachines(vue, filtre, q string) filtresPage {
	f := filtresPage{Vue: "site", Q: strings.TrimSpace(q)}
	if slices.Contains(vuesMachines, vue) {
		f.Vue = vue
	}
	if slices.Contains(filtresMachines, filtre) {
		f.Filtre = filtre
	}
	f.Q = couperUTF8(f.Q, 100) // recherche bornée : rien à gagner au-delà
	return f
}

// avecListes : site et groupe choisis dans les listes (bornés).
func (f filtresPage) avecListes(site, groupe string) filtresPage {
	f.Site, f.Groupe = strings.TrimSpace(site), strings.TrimSpace(groupe)
	if len(f.Site) > 100 {
		f.Site = ""
	}
	if len(f.Groupe) > 100 {
		f.Groupe = ""
	}
	return f
}

// Lien : adresse de la page avec ces choix, en changeant une seule clé.
// Les valeurs par défaut sont omises (adresse courte).
func (f filtresPage) Lien(cle, valeur string) string {
	switch cle {
	case "vue":
		f.Vue = valeur
	case "filtre":
		f.Filtre = valeur
	case "q":
		f.Q = valeur
	case "site":
		f.Site = valeur
	case "groupe":
		f.Groupe = valeur
	}
	var p []string
	if f.Vue != "site" {
		p = append(p, "vue="+f.Vue)
	}
	if f.Filtre != "" {
		p = append(p, "filtre="+f.Filtre)
	}
	if f.Q != "" {
		p = append(p, "q="+url.QueryEscape(f.Q))
	}
	if f.Site != "" {
		p = append(p, "site="+url.QueryEscape(f.Site))
	}
	if f.Groupe != "" {
		p = append(p, "groupe="+url.QueryEscape(f.Groupe))
	}
	if len(p) == 0 {
		return "/machines"
	}
	return "/machines?" + strings.Join(p, "&")
}

// compteursFiltres : nombre de machines derrière chaque filtre (après la
// recherche), affiché sur les boutons.
type compteursFiltres struct {
	Toutes, Problemes, Agents, Collecteurs int
	AValider                               int // machines à éléments « à valider » (pastille du menu, SPEC § 546)
}

// groupeMachines : un bloc de la page (un site, un groupe, ou la liste).
type groupeMachines struct {
	Titre     string // vide : « sans site » / « sans groupe » ; vue liste : pas de titre
	Machines  []vueMachine
	Problemes int
	Securite  int            // machines à mettre à jour (paquets de sécurité), pas un problème (SPEC § 546)
	Lignes    []tuileMachine // les mêmes que Machines, avec leurs mesures : présentation « Tableau »
	Tuiles    []tuileMachine // présentation en tuiles (SPEC § 120)
	Petites   []tuileMachine // machines sans mesures : petites tuiles (SPEC § 265)
	// Grand parc (SPEC § 141) : bloc replié (tout va bien) ou réduit aux
	// machines à regarder ; Total : machines du bloc, Lien : le bloc entier.
	Total    int
	Replie   bool
	Caches   int
	LienTout string
}

// Probleme : machine muette, mise à jour de l'agent en échec, alerte en cours
// ou disque bientôt plein (problemeMachine). Un seul compte pour la case
// « À regarder », le filtre et les blocs (SPEC § 546).
func (v vueMachine) Probleme() bool { return v.Muette || v.MajEchec != "" || v.PointAttention }

// Collecteur : machine de type collecteur du LAN.
func (v vueMachine) Collecteur() bool { return v.Type == "collecteur" }

// garde : la machine passe-t-elle la recherche et le filtre ?
func (f filtresPage) garde(v vueMachine) bool {
	if !f.trouve(v) {
		return false
	}
	if f.Site != "" && !strings.EqualFold(v.Site, f.Site) || f.Groupe != "" && !strings.EqualFold(v.Groupe, f.Groupe) {
		return false
	}
	switch f.Filtre {
	case "problemes":
		return v.Probleme()
	case "agents":
		return !v.Collecteur() && v.ReleveePar == ""
	case "collecteurs":
		return v.Collecteur() || v.ReleveePar != ""
	case "paquets":
		return v.Paquets > 0
	case "securite":
		return v.PaquetsSecurite > 0
	case "valider":
		return v.AValider > 0
	}
	return true
}

// trouve : la recherche (sans casse) est dans le nom, le site, le type ou le groupe.
func (f filtresPage) trouve(v vueMachine) bool {
	if f.Q == "" {
		return true
	}
	// « site:x », « type:x », « groupe:x » : valeur exacte de ce champ
	// (lien « +N » de Réglages › Sites, relecture du 21/11 : la recherche
	// libre comptait aussi les machines dont le nom contient le mot).
	if cle, val, ok := strings.Cut(f.Q, ":"); ok {
		switch cle {
		case "site":
			return strings.EqualFold(v.Site, val)
		case "type":
			return strings.EqualFold(v.Env, val)
		case "groupe":
			return strings.EqualFold(v.Groupe, val)
		}
	}
	q := strings.ToLower(f.Q)
	for _, champ := range []string{v.Nom, v.Site, v.Env, v.Groupe} {
		if strings.Contains(strings.ToLower(champ), q) {
			return true
		}
	}
	return false
}

// compter : nombre de machines par filtre, recherche, site et groupe
// appliqués (comme la liste affichée).
func (f filtresPage) compter(ms []vueMachine) compteursFiltres {
	var c compteursFiltres
	for _, v := range ms {
		if !f.trouve(v) {
			continue
		}
		if f.Site != "" && !strings.EqualFold(v.Site, f.Site) || f.Groupe != "" && !strings.EqualFold(v.Groupe, f.Groupe) {
			continue
		}
		c.Toutes++
		if v.Probleme() {
			c.Problemes++
		}
		if v.AValider > 0 {
			c.AValider++
		}
		if v.Collecteur() || v.ReleveePar != "" {
			c.Collecteurs++
		} else {
			c.Agents++
		}
	}
	return c
}

// regrouperMachines : machines filtrées, rangées en blocs selon la vue. Dans un
// bloc : problèmes en premier, puis par nom ; un équipement relevé par un
// collecteur du même bloc est placé juste sous lui (Sous = vrai).
func regrouperMachines(ms []vueMachine, f filtresPage) []groupeMachines {
	cle := func(v vueMachine) string {
		switch f.Vue {
		case "groupe":
			return v.Groupe
		case "liste":
			return ""
		}
		return v.Site
	}
	parCle := map[string][]vueMachine{}
	var ordre []string
	for _, v := range ms {
		if !f.garde(v) {
			continue
		}
		k := cle(v)
		if _, ok := parCle[k]; !ok {
			ordre = append(ordre, k)
		}
		parCle[k] = append(parCle[k], v)
	}
	// Blocs par nom ; le bloc « sans site » (titre vide) en dernier.
	slices.SortFunc(ordre, func(a, b string) int {
		if (a == "") != (b == "") {
			if a == "" {
				return 1
			}
			return -1
		}
		return strings.Compare(a, b)
	})
	out := make([]groupeMachines, 0, len(ordre))
	for _, k := range ordre {
		g := groupeMachines{Titre: k, Machines: ranger(parCle[k]), Total: len(parCle[k])}
		for _, v := range g.Machines {
			if v.Probleme() {
				g.Problemes++
			}
			if v.PaquetsSecurite > 0 {
				g.Securite++
			}
		}
		out = append(out, g)
	}
	return out
}

// ranger : ordre d'un bloc (voir regrouperMachines).
func ranger(ms []vueMachine) []vueMachine {
	presents := map[string]bool{}
	for _, v := range ms {
		presents[v.Nom] = true
	}
	// Équipements placés sous leur collecteur (s'il est dans le bloc).
	enfants := map[string][]vueMachine{}
	var tete []vueMachine
	for _, v := range ms {
		if v.ReleveePar != "" && presents[v.ReleveePar] {
			v.Sous = true
			enfants[v.ReleveePar] = append(enfants[v.ReleveePar], v)
			continue
		}
		tete = append(tete, v)
	}
	// Un collecteur dont un équipement a un problème remonte avec lui.
	probleme := func(v vueMachine) bool {
		if v.Probleme() {
			return true
		}
		return slices.ContainsFunc(enfants[v.Nom], vueMachine.Probleme)
	}
	parProbleme := func(a, b vueMachine) int {
		pa, pb := probleme(a), probleme(b)
		if pa != pb {
			if pa {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Nom, b.Nom)
	}
	slices.SortFunc(tete, parProbleme)
	out := make([]vueMachine, 0, len(ms))
	for _, v := range tete {
		out = append(out, v)
		e := enfants[v.Nom]
		slices.SortFunc(e, parProbleme)
		out = append(out, e...)
	}
	return out
}

// --- Machines en attente : deux signaux pour regarder à deux fois ---------
// Ce ne sont que des indices (pastilles orange) : rien n'est bloqué.

// nomsBanals : noms d'hôte laissés par défaut par les installations
// courantes. Une alerte « debian ne répond plus » ne dit pas de quelle
// machine il s'agit, et un second « debian » serait refusé.
var nomsBanals = map[string]bool{
	"localhost": true, "localhost.localdomain": true, "localdomain": true,
	"debian": true, "ubuntu": true, "raspberrypi": true, "raspberry": true, "pi": true,
	"pve": true, "proxmox": true, "dietpi": true, "armbian": true, "alpine": true,
	"centos": true, "fedora": true, "rocky": true, "almalinux": true, "archlinux": true,
	"linux": true, "server": true, "serveur": true, "vps": true, "host": true,
	"machine": true, "test": true, "default": true, "node": true, "srv": true,
}

// prefixesBanals : noms générés par les hébergeurs (« vps-1a2b3c4d » chez
// OVH, « ip-10-0-0-5 » chez AWS, « ubuntu-s-1vcpu-1gb… » chez DigitalOcean).
var prefixesBanals = []string{"vps-", "ip-", "ubuntu-", "debian-", "localhost"}

// nomBanal : nom proposé par la machine (pas choisi au jeton) et trop
// commun pour reconnaître la machine.
func nomBanal(nom string) bool {
	n := strings.ToLower(nom)
	if nomsBanals[n] {
		return true
	}
	for _, p := range prefixesBanals {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// reseauDe : réseau d'une adresse (/24 en IPv4, /64 en IPv6). Deux
// machines derrière la même box ou chez le même hébergeur y tombent souvent.
func reseauDe(ip string) (netip.Prefix, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		// Adresse avec port (« 203.0.113.7:51234 ») : on garde l'adresse.
		ap, err2 := netip.ParseAddrPort(strings.TrimSpace(ip))
		if err2 != nil {
			return netip.Prefix{}, false
		}
		a = ap.Addr()
	}
	a = a.Unmap()
	bits := 64
	if a.Is4() {
		bits = 24
	}
	p, err := a.Prefix(bits)
	return p, err == nil
}

// reseauxConnus : réseaux des machines approuvées (dernière adresse vue et
// adresse d'enrôlement).
func reseauxConnus(approuvees []vueMachine) map[netip.Prefix]bool {
	out := map[netip.Prefix]bool{}
	for _, m := range approuvees {
		for _, ip := range []string{m.DerniereIP, m.IPEnrolement} {
			if p, ok := reseauDe(ip); ok {
				out[p] = true
			}
		}
	}
	return out
}

// adresseInconnue : la demande vient d'un réseau où aucune machine
// approuvée n'a été vue. Rien n'est signalé tant qu'aucune machine n'est
// connue (première machine) ou si l'adresse est illisible.
func adresseInconnue(ip string, connus map[netip.Prefix]bool) bool {
	if len(connus) == 0 {
		return false
	}
	p, ok := reseauDe(ip)
	return ok && !connus[p]
}

// seuilCompact : au-delà, la page est compacte (blocs sans problème repliés,
// seules les machines à regarder listées), sauf recherche ou filtre.
const seuilCompact = 50

// compacter : grand parc (SPEC § 141, maquette validée le 27/11).
func compacter(gs []groupeMachines, f filtresPage) {
	for i := range gs {
		g := &gs[i]
		cle := "site"
		if f.Vue == "groupe" {
			cle = "groupe"
		}
		g.LienTout = f.Lien(cle, g.Titre)
		if f.Vue == "liste" || g.Titre == "" {
			g.LienTout = f.Lien("filtre", "")
		}
		if g.Problemes == 0 {
			g.Replie, g.Machines = true, nil
			continue
		}
		var garde []vueMachine
		for _, v := range g.Machines {
			if v.Probleme() {
				garde = append(garde, v)
			}
		}
		g.Caches = len(g.Machines) - len(garde)
		g.Machines = garde
	}
}

// --- Adresse du serveur appelée par les machines (SPEC § 172) --------------

// hoteReglage : nom d'hôte de l'adresse d'ingestion réglée, sous la même
// forme que celle notée par l'ingestion (minuscules, sans « :443 ») ; vide
// si l'adresse n'est pas renseignée.
func hoteReglage(ingestion string) string {
	u, err := url.Parse(ingestion)
	if err != nil || ingestion == "" {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Host), ":443")
}

// autreAdresse : la machine a appelé une adresse connue, différente de
// l'adresse d'ingestion réglée.
func autreAdresse(vue, reglee string) bool {
	return vue != "" && reglee != "" && vue != reglee
}

// marquerAutresAdresses : marque les machines qui appellent une autre
// adresse et les renvoie (pour le bandeau de la page Machines). Les
// équipements relevés par un collecteur n'appellent rien eux-mêmes : leur
// adresse est vide, ils ne sont jamais marqués.
func marquerAutresAdresses(ms []vueMachine, reglee string) []vueMachine {
	var out []vueMachine
	for i := range ms {
		if ms[i].AutreAdresse = autreAdresse(ms[i].AdresseVue, reglee); ms[i].AutreAdresse {
			out = append(out, ms[i])
		}
	}
	return out
}
