// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Schéma réseau, lot 4 (SPEC § 214.9) : le schéma « en données », pour les
// exports complets (draw.io, GraphML, CSV, JSON). Contrairement au dessin
// de la page, rien n'est replié : toutes les adresses, toutes les VM, tous
// les conteneurs, tous les appareils (réponse 3 de la maquette du 13/12).
//
// Un élément a au plus un parent (site → sous-réseau → adresse ; switch →
// appareil ; hôte → VM → conteneur) : le schéma est une forêt. Chaque lien
// relie un élément à son parent et porte le détail du branchement (ports,
// vitesse, d'où il est connu, débits).

// grapheSchema : éléments et liens d'une vue.
type grapheSchema struct {
	Elements []elementGraphe `json:"elements"`
	Liens    []lienGraphe    `json:"liens"`
}

// elementGraphe : un élément (site, sous-réseau, adresse, switch, hôte, VM…).
// Genre : code stable (voir genresGraphe) ; Etat : ok, avertissement,
// alerte, arrete, inconnu, conflit ou vide (sans objet).
type elementGraphe struct {
	ID      string            `json:"id"`
	Genre   string            `json:"genre"`
	Nom     string            `json:"nom"`
	Detail  string            `json:"detail,omitempty"`
	Etat    string            `json:"etat,omitempty"`
	Site    string            `json:"site,omitempty"`
	Parent  string            `json:"parent,omitempty"`
	IP      string            `json:"ip,omitempty"`
	MAC     string            `json:"mac,omitempty"`
	Machine string            `json:"machine,omitempty"` // machine du parc
	Infos   map[string]string `json:"infos,omitempty"`   // le reste (plateforme, système…)
	// Couleur : bord d'un sous-réseau, couleur de son VLAN (draw.io,
	// GraphML ; SPEC § 255.9) ; "" : bord normal.
	Couleur string `json:"-"`
}

// lienGraphe : un lien entre un élément (Cible) et son parent (Source).
// Genre : contient, cable, wifi, wan, heberge.
type lienGraphe struct {
	Source      string   `json:"source"`
	Cible       string   `json:"cible"`
	Genre       string   `json:"genre"`
	PortSource  string   `json:"port_source,omitempty"`
	PortCible   string   `json:"port_cible,omitempty"`
	VitesseMbps float64  `json:"vitesse_mbps,omitempty"`
	Origine     string   `json:"origine,omitempty"` // lldp, cdp, unifi, mac
	Deduit      bool     `json:"deduit,omitempty"`
	Lent        bool     `json:"lent,omitempty"`
	DebitBas    *float64 `json:"debit_bas_bps,omitempty"`  // vers l'élément (onglet Débits)
	DebitHaut   *float64 `json:"debit_haut_bps,omitempty"` // vers son parent
	Occupation  *float64 `json:"occupation,omitempty"`     // 0 à 1
	// VLAN du port d'accès (0 : inconnu) ou trunk (SPEC § 255.9) ;
	// Couleur : trait du câble (draw.io, GraphML).
	VLAN    int    `json:"vlan,omitempty"`
	Trunk   bool   `json:"trunk,omitempty"`
	Couleur string `json:"-"`
}

// genresGraphe : libellé affiché de chaque genre (CSV, draw.io).
var genresGraphe = map[string]string{
	"internet":           "Internet",
	"site":               "Site",
	"sous-reseau":        "Sous-réseau",
	"adresses-publiques": "Adresses publiques",
	"adresse":            "Adresse",
	"routeur":            "Routeur",
	"switch":             "Switch",
	"borne":              "Borne Wi-Fi",
	"switch-non-gere":    "Switch non géré",
	"appareil":           "Appareil",
	"telephone":          "Téléphone IP",
	"poste":              "Poste de travail",
	"inconnu":            "Appareil inconnu",
	"client-wifi":        "Client Wi-Fi",
	"machine":            "Machine",
	"hote":               "Hôte",
	"conteneur":          "Conteneur",
}

// libelleGenre : libellé d'un genre (VM, LXC… : leur libellé d'invité).
func (q *req) libelleGenre(g string) string {
	if l, ok := genresGraphe[g]; ok {
		return q.T(l)
	}
	if gi, ok := genresInvites[g]; ok {
		return gi.libelle
	}
	return strings.ToUpper(g)
}

// etatsGraphe : libellé de chaque état (CSV).
var etatsGraphe = map[string]string{
	"ok":            "OK",
	"avertissement": "avertissement",
	"alerte":        "alerte",
	"arrete":        "arrêté",
	"inconnu":       "inconnu",
	"conflit":       "conflit",
}

// etatGravite : état d'une gravité d'alerte (0, 1, 2).
func etatGravite(g int) string {
	switch g {
	case 2:
		return "alerte"
	case 1:
		return "avertissement"
	}
	return "ok"
}

// etatPoint : état d'un point du dessin (ok, att, err, gris).
func etatPoint(pt string) string {
	switch pt {
	case "err":
		return "alerte"
	case "att":
		return "avertissement"
	case "gris":
		return "arrete"
	case "ok":
		return "ok"
	}
	return ""
}

// ajouter : un élément (un identifiant déjà vu est ignoré : un élément
// n'apparaît qu'une fois).
func (g *grapheSchema) ajouter(e elementGraphe, vus map[string]bool) bool {
	if vus[e.ID] {
		return false
	}
	vus[e.ID] = true
	g.Elements = append(g.Elements, e)
	return true
}

// infos : carte des informations non vides.
func infos(kv ...string) map[string]string {
	var m map[string]string
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			continue
		}
		if m == nil {
			m = map[string]string{}
		}
		m[kv[i]] = kv[i+1]
	}
	return m
}

// --- Vue logique ------------------------------------------------------------------------

// grapheLogique : Internet → sites → sous-réseaux → adresses (toutes).
func (q *req) grapheLogique(cadres []cadreLogique, etats etatsAlertes) *grapheSchema {
	g := &grapheSchema{}
	vus := map[string]bool{}
	g.ajouter(elementGraphe{ID: "internet", Genre: "internet", Nom: "Internet"}, vus)
	for _, cl := range cadres {
		idSite := "site:" + cl.site
		nomSite := q.Tf("Site %s", cl.site)
		if cl.site == "" {
			nomSite = q.T("Sans site")
		}
		if g.ajouter(elementGraphe{ID: idSite, Genre: "site", Nom: nomSite, Site: cl.site, Parent: "internet"}, vus) {
			g.Liens = append(g.Liens, lienGraphe{Source: "internet", Cible: idSite, Genre: "contient"})
		}
		titre, sous := q.titreCadre(cl)
		e := elementGraphe{ID: cl.cle, Genre: "sous-reseau", Nom: titre, Detail: sous, Site: cl.site, Parent: idSite}
		if cl.publique {
			e.Genre = "adresses-publiques"
		} else {
			e.Infos = infos("prefixe", cl.reseau.Prefixe.String(), "occupation_pct", strconv.Itoa(cl.reseau.Pct))
			if cl.reseau.VLAN > 0 {
				e.Infos["vlan"] = strconv.Itoa(cl.reseau.VLAN)
				e.Couleur = etats.palette.couleur(cl.reseau.VLAN)
			}
		}
		g.ajouter(e, vus)
		g.Liens = append(g.Liens, lienGraphe{Source: idSite, Cible: cl.cle, Genre: "contient"})
		for _, a := range cl.adresses {
			id := "ip:" + a.IP.String()
			etat := "ok"
			switch classe, _ := classeAdresse(a, etats); classe {
			case "panne":
				etat = "alerte"
			case "conflit":
				etat = "conflit"
			case "attention":
				etat = "avertissement"
			case "inconnu", "releve-muet":
				etat = "inconnu"
			}
			ea := elementGraphe{ID: id, Genre: "adresse", Nom: q.nomAdresse(a), Detail: a.IP.String(), Etat: etat, Site: cl.site,
				Parent: cl.cle, IP: a.IP.String(), MAC: a.MAC, Machine: a.Machine,
				Infos: infos("interface", a.Iface, "note", a.Note, "vue_le", dateRFC(a.Derniere))}
			if g.ajouter(ea, vus) {
				g.Liens = append(g.Liens, lienGraphe{Source: cl.cle, Cible: id, Genre: "contient"})
			}
		}
	}
	return g
}

// --- Vue physique et onglet Débits --------------------------------------------------------

// genrePhysGraphe : code du genre d'un appareil.
func genrePhysGraphe(a *appareilPhys) string {
	switch a.genre {
	case genreRouteur, genreSwitch, genreBorne, genreTelephone, genrePoste, genreInconnu:
		return a.genre
	case genreNonGere:
		return "switch-non-gere"
	case genreHote:
		return "hote"
	case genreServeur:
		if a.machine != "" {
			return "machine"
		}
	}
	return "appareil"
}

// graphePhysique : appareils, câbles et ports (tous, rien de replié) ;
// débits si debits (onglet Débits).
func (c *Console) graphePhysique(q *req, p *physique, ws []wanDebits, etats etatsAlertes, site string, debits bool) *grapheSchema {
	g := &grapheSchema{}
	vus := map[string]bool{}
	groupes := p.groupes(site)
	parSite := len(groupes) > 1
	for _, gr := range groupes {
		racine := ""
		if parSite {
			racine = "site:" + gr.site
			nom := q.Tf("Site %s", gr.site)
			if gr.site == "" {
				nom = q.T("Sans site")
			}
			g.ajouter(elementGraphe{ID: racine, Genre: "site", Nom: nom, Site: gr.site}, vus)
		}
		var parcourir func(a *appareilPhys, parent string)
		parcourir = func(a *appareilPhys, parent string) {
			id := "p:" + a.cle
			e := elementGraphe{ID: id, Genre: genrePhysGraphe(a), Nom: a.nom, Detail: c.sousPhys(q, a), Site: gr.site, Parent: parent,
				IP: a.ip, MAC: a.mac, Machine: a.machine, Infos: infos("source", a.source)}
			if a.genre == genreNonGere {
				e.Etat = ""
			} else if a.genre == genreInconnu && a.machine == "" {
				e.Etat = "inconnu"
			} else {
				e.Etat = etats.etatMachine(a.machine)
			}
			if !g.ajouter(e, vus) {
				return
			}
			if parent != "" {
				l := lienGraphe{Source: parent, Cible: id, Genre: "cable"}
				if a.lien != nil && a.parent != nil {
					l.PortSource, l.PortCible = a.lien.portDe(a.parent)
					l.VitesseMbps, l.Origine, l.Deduit, l.Lent = a.lien.vitesse, a.lien.source, a.lien.deduit, a.lien.lent
					if !debits {
						l.VLAN, l.Trunk = a.lien.vlan, a.lien.trunk
						l.Couleur = etats.palette.couleur(a.lien.vlan)
						if l.Trunk {
							l.Couleur = couleurTrunk
						}
					}
					if a.lien.wifi {
						l.Genre = "wifi"
					}
					if a.lien.source == "hote" { // invité sous son hôte
						l.Genre = "heberge"
					}
					if debits && a.lien.aDebit {
						bas, haut := a.lien.bas, a.lien.haut
						l.DebitBas, l.DebitHaut = &bas, &haut
						if a.lien.occ >= 0 {
							occ := a.lien.occ
							l.Occupation = &occ
						}
					}
				}
				g.Liens = append(g.Liens, l)
			}
			for _, en := range a.enfants {
				parcourir(en, id)
			}
			// Clients Wi-Fi de la borne (noms seulement).
			for i, nom := range a.wifi {
				idw := fmt.Sprintf("w:%s/%d", a.cle, i+1)
				if g.ajouter(elementGraphe{ID: idw, Genre: "client-wifi", Nom: nom, Site: gr.site, Parent: id}, vus) {
					g.Liens = append(g.Liens, lienGraphe{Source: id, Cible: idw, Genre: "wifi"})
				}
			}
		}
		for _, r := range gr.racines {
			parent := racine
			if r.genre == genreRouteur {
				// Internet au-dessus de chaque routeur racine (comme le dessin).
				idi := "internet:" + r.cle
				g.ajouter(elementGraphe{ID: idi, Genre: "internet", Nom: "Internet", Site: gr.site, Parent: racine}, vus)
				if racine != "" {
					g.Liens = append(g.Liens, lienGraphe{Source: racine, Cible: idi, Genre: "contient"})
				}
				parent = idi
			} else if racine != "" {
				g.Liens = append(g.Liens, lienGraphe{Source: racine, Cible: "p:" + r.cle, Genre: "contient"})
			}
			nb := len(g.Liens)
			parcourir(r, parent)
			if r.genre != genreRouteur && racine != "" && nb < len(g.Liens) && g.Liens[nb].Source == racine {
				g.Liens = slices.Delete(g.Liens, nb, nb+1) // un site contient, il n'est pas câblé
			}
			// Lien WAN (Internet → routeur) : genre wan, débits du WAN.
			if r.genre == genreRouteur && nb < len(g.Liens) && g.Liens[nb].Cible == "p:"+r.cle {
				l := &g.Liens[nb]
				l.Genre = "wan"
				if w := wanDe(ws, r); debits && w != nil && w.ok {
					bas, haut := w.bas, w.haut
					l.DebitBas, l.DebitHaut = &bas, &haut
					if occ := w.occupation(); occ >= 0 {
						l.Occupation = &occ
					}
				}
			}
		}
		for _, m := range gr.sansLien {
			id := "m:" + m.Nom
			g.ajouter(elementGraphe{ID: id, Genre: "machine", Nom: m.Nom, Detail: q.T("branchement inconnu"), Etat: etats.etatMachine(m.Nom),
				Site: m.Site, Parent: racine, Machine: m.Nom}, vus)
			if racine != "" {
				g.Liens = append(g.Liens, lienGraphe{Source: racine, Cible: id, Genre: "contient"})
			}
		}
		// Accès Internet direct (VPS) : Internet → machine, débit de sa carte.
		if len(gr.directes) > 0 {
			idi := "internet:direct:" + gr.site
			g.ajouter(elementGraphe{ID: idi, Genre: "internet", Nom: "Internet", Site: gr.site, Parent: racine}, vus)
			if racine != "" {
				g.Liens = append(g.Liens, lienGraphe{Source: racine, Cible: idi, Genre: "contient"})
			}
			for _, m := range gr.directes {
				id := "m:" + m.Nom
				if !g.ajouter(elementGraphe{ID: id, Genre: "machine", Nom: m.Nom, Detail: q.T("accès Internet direct"), Etat: etats.etatMachine(m.Nom),
					Site: m.Site, Parent: idi, Machine: m.Nom}, vus) {
					continue
				}
				l := lienGraphe{Source: idi, Cible: id, Genre: "wan"}
				if x := p.liensDirects[m.Nom]; debits && x != nil && x.aDebit {
					bas, haut := x.bas, x.haut
					l.DebitBas, l.DebitHaut = &bas, &haut
					if x.occ >= 0 {
						occ := x.occ
						l.Occupation = &occ
					}
				}
				g.Liens = append(g.Liens, l)
			}
		}
	}
	return g
}

// --- Vue Hébergement -------------------------------------------------------------------

// grapheHebergement : hôtes → VM et conteneurs système → conteneurs (tous),
// puis les machines sans VM ni conteneur.
func (c *Console) grapheHebergement(q *req, h *hebergement, etats etatsAlertes, site string) *grapheSchema {
	g := &grapheSchema{}
	vus := map[string]bool{}
	sites := h.sitesVus()
	parSite := site == "" && len(sites) > 1
	idSite := func(s string) string {
		if !parSite {
			return ""
		}
		id := "site:" + s
		nom := q.Tf("Site %s", s)
		if s == "" {
			nom = q.T("Sans site")
		}
		g.ajouter(elementGraphe{ID: id, Genre: "site", Nom: nom, Site: s}, vus)
		return id
	}
	lier := func(parent, id, genre string) {
		if parent != "" {
			g.Liens = append(g.Liens, lienGraphe{Source: parent, Cible: id, Genre: genre})
		}
	}
	conteneurs := func(ls []ligneConteneur, parent, s string) {
		for _, l := range ls {
			id := "c:" + l.Machine + "/" + l.Nom
			pt, _ := pointConteneur(l, etats)
			e := elementGraphe{ID: id, Genre: "conteneur", Nom: l.Nom, Detail: q.sousConteneur(l), Etat: etatPoint(pt), Site: s, Parent: parent,
				Machine: l.Machine, Infos: infos("image", l.Image, "projet", l.Projet)}
			if g.ajouter(e, vus) {
				lier(parent, id, "heberge")
			}
		}
	}
	for _, nom := range h.ordre {
		x := h.hotes[nom]
		m := x.m
		parent := idSite(m.Site)
		idh := "m:" + m.Nom
		if g.ajouter(elementGraphe{ID: idh, Genre: "hote", Nom: m.Nom, Detail: q.sousHote(x), Etat: etats.etatMachine(m.Nom),
			Site: m.Site, Parent: parent, Machine: m.Nom, Infos: infos("plateformes", strings.Join(x.plateformes(), ", "))}, vus) {
			lier(parent, idh, "contient")
		}
		for _, inv := range x.invites {
			id := "g:" + inv.hote + "/" + inv.id
			pt, _ := pointInvite(inv, etats)
			nomInv := inv.nom
			if nomInv == "" {
				nomInv = inv.typeAffiche() + " " + inv.id
			}
			en := "non"
			if inv.enMarche {
				en = "oui"
			}
			etat := etatPoint(pt)
			if pt == "gris" && inv.enMarche {
				etat = "inconnu" // collecteur muet, pas un invité arrêté
			}
			e := elementGraphe{ID: id, Genre: inv.genre, Nom: nomInv, Detail: q.sousInvite(inv), Etat: etat, Site: m.Site, Parent: idh,
				Machine: inv.machine, Infos: infos("plateforme", inv.plateforme, "id_invite", inv.id, "systeme", inv.systeme, "outils", inv.outils,
					"en_marche", en, "vcpu", nombreGraphe(inv.coeurs), "memoire_octets", nombreGraphe(inv.memMax),
					"instantanes", nombreGraphe(float64(inv.instantanes)))}
			if inv.sansSauvegarde {
				e.Infos = ajouterInfo(e.Infos, "sauvegarde", "aucune")
			}
			if g.ajouter(e, vus) {
				lier(idh, id, "heberge")
			}
			if inv.machine != "" {
				conteneurs(h.cont[inv.machine], id, m.Site)
			}
		}
		conteneurs(x.conteneurs, idh, m.Site)
	}
	for _, m := range h.seules {
		parent := idSite(m.Site)
		id := "m:" + m.Nom
		if g.ajouter(elementGraphe{ID: id, Genre: "machine", Nom: m.Nom, Detail: q.T("sans VM ni conteneur"), Etat: etats.etatMachine(m.Nom),
			Site: m.Site, Parent: parent, Machine: m.Nom}, vus) {
			lier(parent, id, "contient")
		}
	}
	return g
}

// ajouterInfo : une information de plus.
func ajouterInfo(m map[string]string, k, v string) map[string]string {
	if m == nil {
		m = map[string]string{}
	}
	m[k] = v
	return m
}

// dateRFC : date au format RFC 3339 (UTC), "" si inconnue.
func dateRFC(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// nombreGraphe : « 4 », « 0.5 » ; "" pour 0.
func nombreGraphe(f float64) string {
	if f == 0 {
		return ""
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// --- Placement (draw.io, GraphML) -----------------------------------------------------------

// boiteGraphe : place d'un élément dans le fichier exporté, et trajet du
// lien vers son parent (draw.io, yEd) : départ sous le parent (abscisse
// SortieX), coudes (points absolus), arrivée par la gauche (feuille en
// colonne, Gauche) ou par le haut.
type boiteGraphe struct {
	X, Y, L, H float64
	SortieX    float64
	Coudes     [][2]float64
	Gauche     bool
}

// CX : milieu de la boîte.
func (b boiteGraphe) CX() float64 { return b.X + b.L/2 }

const (
	lNoeudG    = 230.0 // élément qui a des enfants
	hNoeudG    = 50.0
	lFeuilleG  = 210.0 // élément sans enfant
	hFeuilleG  = 38.0
	h3LignesG  = 14.0   // de plus pour une 3e ligne (port et vitesse du lien)
	ecartG     = 30.0   // entre deux sous-arbres
	descenteG  = 70.0   // d'un parent à ses sous-arbres
	retraitG   = 30.0   // décalage d'une colonne de feuilles
	troncG     = 14.0   // tronc d'une colonne, à gauche des feuilles
	largeurMax = 3200.0 // au-delà, les arbres suivants passent à la ligne
)

// placerGraphe : place de chaque élément, tout automatique (même idée que
// le dessin de la page) : les feuilles d'un élément en colonne sous lui
// (un tronc à gauche), ses sous-arbres côte à côte en dessous (une barre
// au-dessus), lui centré au-dessus ; les arbres côte à côte, à la ligne
// au-delà de largeurMax. troisLignes : éléments dont la boîte porte une
// 3e ligne (port et vitesse du lien). Linéaire en nombre d'éléments.
func placerGraphe(g *grapheSchema, troisLignes map[string]bool) map[string]boiteGraphe {
	enfants := map[string][]string{}
	connus := map[string]bool{}
	for _, e := range g.Elements {
		connus[e.ID] = true
	}
	var racines []string
	for _, e := range g.Elements {
		if e.Parent != "" && connus[e.Parent] && e.Parent != e.ID {
			enfants[e.Parent] = append(enfants[e.Parent], e.ID)
		} else {
			racines = append(racines, e.ID)
		}
	}
	haut := func(id string, base float64) float64 {
		if troisLignes[id] {
			return base + h3LignesG
		}
		return base
	}
	pos := make(map[string]boiteGraphe, len(g.Elements))
	// largeur : place d'un sous-arbre (calculée une fois).
	larg := map[string]float64{}
	var largeur func(id string, prof int) float64
	largeur = func(id string, prof int) float64 {
		if l, ok := larg[id]; ok {
			return l
		}
		ks := enfants[id]
		l := lFeuilleG
		if len(ks) > 0 && prof < 64 { // profondeur bornée (aucune boucle possible, par prudence)
			l = 0.0
			nbFeuilles := 0
			for _, k := range ks {
				if len(enfants[k]) == 0 {
					nbFeuilles++
				} else {
					if l > 0 {
						l += ecartG
					}
					l += largeur(k, prof+1)
				}
			}
			if nbFeuilles > 0 {
				if l > 0 {
					l += ecartG
				}
				l += retraitG + lFeuilleG
			}
			l = max(l, lNoeudG)
		}
		larg[id] = l
		return l
	}
	// colonne : feuilles empilées à partir de (x, y), un tronc à gauche ;
	// coudes : trajet jusqu'au tronc ; renvoie le bas.
	colonne := func(feuilles []string, x, y float64, sortie float64, coudes [][2]float64) float64 {
		yy := y
		for _, k := range feuilles {
			h := haut(k, hFeuilleG)
			c := append(append([][2]float64{}, coudes...), [2]float64{x + troncG, yy + h/2})
			pos[k] = boiteGraphe{X: x + retraitG, Y: yy, L: lFeuilleG, H: h, SortieX: sortie, Coudes: c, Gauche: true}
			yy += h + 10
		}
		return yy - 10
	}
	var placer func(id string, x, y float64, prof int) float64 // renvoie le bas
	placer = func(id string, x, y float64, prof int) float64 {
		ks := enfants[id]
		if len(ks) == 0 || prof >= 64 {
			pos[id] = boiteGraphe{X: x, Y: y, L: lFeuilleG, H: haut(id, hFeuilleG)}
			return y + pos[id].H
		}
		l := largeur(id, prof)
		h := haut(id, hNoeudG)
		var feuilles, arbres []string
		for _, k := range ks {
			if len(enfants[k]) == 0 {
				feuilles = append(feuilles, k)
			} else {
				arbres = append(arbres, k)
			}
		}
		if len(arbres) == 0 {
			// Seulement des feuilles : en colonne sous l'élément, le tronc
			// part de son coin bas gauche.
			pos[id] = boiteGraphe{X: x, Y: y, L: lNoeudG, H: h}
			return colonne(feuilles, x, y+h+16, x+troncG, nil)
		}
		pos[id] = boiteGraphe{X: x + (l-lNoeudG)/2, Y: y, L: lNoeudG, H: h}
		cx := pos[id].CX()
		ys := y + h + descenteG
		barre := ys - descenteG/2 // barre horizontale sous l'élément
		bas := y + h
		xx := x
		if len(feuilles) > 0 {
			bas = max(bas, colonne(feuilles, xx, ys, cx, [][2]float64{{cx, barre}, {xx + troncG, barre}}))
			xx += retraitG + lFeuilleG + ecartG
		}
		for _, k := range arbres {
			bas = max(bas, placer(k, xx, ys, prof+1))
			b := pos[k]
			b.SortieX, b.Coudes = cx, [][2]float64{{cx, barre}, {b.CX(), barre}}
			pos[k] = b
			xx += largeur(k, prof+1) + ecartG
		}
		return bas
	}
	x, y, basLigne := 20.0, 20.0, 20.0
	for _, r := range racines {
		l := largeur(r, 0)
		if x > 20 && x+l > largeurMax {
			x, y = 20, basLigne+80
		}
		basLigne = max(basLigne, placer(r, x, y, 0))
		x += l + ecartG*2
	}
	return pos
}
