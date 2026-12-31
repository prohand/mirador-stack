// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"

	"mirador-stack/internal/server/auth"
)

// Menu réorganisable (SPEC § 79) : chaque compte peut changer l'ordre des
// entrées (dans leur groupe) et en masquer, avec un menu pour l'ordinateur
// et un autre pour le téléphone, et choisir les 4 raccourcis de la barre du
// bas du téléphone. Les deux ordres sont rendus dans la page (classes
// o-N / t-N, CSS `order` selon la largeur) : pas de script nécessaire.

// entreeMenu : une entrée possible du menu.
type entreeMenu struct {
	Cle, Href, Icone, Libelle string
	Groupe                    int  // rang dans groupesMenu ; 0 : accès direct, en haut
	Admin                     bool // seulement pour un admin
	Fixe                      bool // ne peut pas être masquée (pour ne jamais se bloquer)
	// Court : libellé de la barre du bas du téléphone, si le libellé est
	// trop long pour y tenir sur une ligne (retour du 20/11).
	Court string
	// Option : entrée montrée seulement si l'option est activée dans les
	// réglages (« ipam » : Réglages › IPAM, SPEC § 158).
	Option string
}

// groupeMenu : une ligne qui se déplie (SPEC § 424).
type groupeMenu struct {
	Titre, Icone string
	Ouvert       bool // déplié d'office (ensuite : choix gardé par le navigateur)
}

// groupesMenu : le groupe 0 n'a pas de titre, ses entrées sont toujours
// visibles ; les autres se déplient d'un clic (18-menu-editor.js).
var groupesMenu = []groupeMenu{
	{},
	{Titre: "Infrastructure", Icone: "couches", Ouvert: true},
	{Titre: "Réseau", Icone: "globe"},
	{}, // Analyse, réduit à Tableaux (SPEC § 584) : place gardée, les navigateurs retiennent les replis par rang
	{Titre: "Configuration", Icone: "reglages"},
}

// pasGroupe : place gardée pour un groupe dans les classes o-N / t-N
// (titre compris) ; 5 × 18 = 90, soit o-0 à o-89 dans la feuille de style.
const pasGroupe = 18

// entreesMenu : ordre par défaut, groupe par groupe.
var entreesMenu = []entreeMenu{
	{Cle: "accueil", Href: "/", Icone: "ensemble", Libelle: "Vue d'ensemble", Court: "Accueil"},
	{Cle: "alertes", Href: "/alerts", Icone: "alertes", Libelle: "Alertes"},
	{Cle: "logs", Href: "/logs", Icone: "logs", Libelle: "Logs"},
	// Cybersécurité (SPEC § 348) : administrateurs (comptes, clés, adresses) ;
	// un compte « Lecture seule » y trouve Flux bloqués (lienDe, SPEC § 584).
	{Cle: "cyber", Href: "/cybersecurity", Icone: "bouclier", Libelle: "Cybersécurité", Court: "Cyber"},
	{Cle: "tableaux", Href: "/dashboards", Icone: "tableaux", Libelle: "Tableaux"},

	{Cle: "machines", Href: "/machines", Icone: "machines", Libelle: "Machines", Groupe: 1},
	{Cle: "conteneurs", Href: "/containers", Icone: "conteneur", Libelle: "Conteneurs", Option: "docker", Groupe: 1},
	{Cle: "services", Href: "/applications", Icone: "activite", Libelle: "Applications", Groupe: 1},
	// Bases de données (SPEC § 406) : seulement si mirador en suit une.
	{Cle: "bases", Href: cheminBases, Icone: "base", Libelle: "Bases de données", Court: "Bases", Option: "bases", Groupe: 1},
	{Cle: "taches", Href: "/tasks", Icone: "calendrier", Libelle: "Tâches planifiées", Court: "Tâches", Groupe: 1},
	{Cle: "sauvegardes", Href: "/backups", Icone: "sauvegarde", Libelle: "Sauvegardes", Option: "sauvegardes", Groupe: 1},
	// Consommation électrique (SPEC § 433) : si un onduleur ou une carte de
	// gestion la donne.
	{Cle: "energie", Href: cheminEnergie, Icone: "eclair", Libelle: "Consommation", Court: "Énergie", Option: "energie", Groupe: 1},

	{Cle: "sondes", Href: "/probes", Icone: "globe", Libelle: "Sondes", Groupe: 2},
	// Domaines (SPEC § 393) : expiration, DNS, mails, certificats.
	{Cle: "domaines", Href: "/domains", Icone: "cadenas", Libelle: "Domaines", Groupe: 2},
	// Messagerie (SPEC § 375) : administrateurs, si un serveur est réglé.
	{Cle: "mail", Href: cheminMail, Icone: "courrier", Libelle: "Messagerie", Court: "Mails", Admin: true, Option: "mail", Groupe: 2},
	// Tunnels Pangolin (SPEC § 411) : administrateurs, si un serveur est réglé.
	{Cle: "tunnels", Href: cheminTunnels, Icone: "routeur", Libelle: "Tunnels", Admin: true, Option: "tunnels", Groupe: 2},
	{Cle: "bande-passante", Href: "/bandwidth", Icone: "vitesse", Libelle: "Bande passante", Court: "Débits", Option: "bande_passante", Groupe: 2},
	// Trafic web (SPEC § 219) : module « à activer » (décoché par défaut).
	{Cle: "trafic-web", Href: "/web-traffic", Icone: "web", Libelle: "Trafic web", Court: "Web", Option: "trafic_web", Groupe: 2},
	// Adresses IP (IPAM, SPEC § 158) : seulement si activé.
	{Cle: "ipam", Href: "/ipam", Icone: "reseau", Libelle: "IPAM", Court: "IPAM", Option: "ipam", Groupe: 2},
	// Schéma réseau (SPEC § 214) : module masquable (affiché d'office).
	{Cle: "schema", Href: "/network-map", Icone: "schema", Libelle: "Schéma réseau", Court: "Schéma", Option: "schema", Groupe: 2},

	{Cle: "regles", Href: "/rules", Icone: "regles", Libelle: "Règles", Groupe: 4},
	// Intégrations (SPEC § 256) : tout ce que mirador relève ou prévient.
	{Cle: "integrations", Href: "/integrations", Icone: "eclair", Libelle: "Intégrations", Groupe: 4, Admin: true},
	{Cle: "reglages", Href: "/settings", Icone: "reglages", Libelle: "Réglages", Groupe: 4, Fixe: true},
	// Santé de mirador (SPEC § 121).
	{Cle: "sante", Href: "/mirador-health", Icone: "jauge", Libelle: "Santé de Mirador", Court: "Santé", Groupe: 4},
}

// entreesRetirees : entrées sorties du menu (SPEC § 452) : Éléments (rangée dans
// Machines), Utilisateurs, Sécurité et Journal d'audit (Réglages › Accès) ;
// puis (SPEC § 584) celles de menuParents et l'écran mural (bouton de Tableaux).
// Encore présentes dans les menus personnalisés : ignorées, jamais refusées.
var entreesRetirees = []string{"elements", "utilisateurs", "securite", "audit", "flux", "crowdsec", "explorer", "mur"}

// menuParents : pages devenues un onglet d'une autre entrée (SPEC § 584) ;
// c'est elle qui est marquée dans le menu.
var menuParents = map[string]string{"flux": "cyber", "crowdsec": "cyber", "explorer": "logs"}

// menuDe : entrée du menu marquée pour cette page.
func (p *Page) menuDe() string {
	if m := menuParents[p.Menu]; m != "" {
		return m
	}
	return p.Menu
}

// ongletPage : un onglet qui mène à une autre page.
type ongletPage struct {
	Titre, Href string
	Actif       bool
	Graves      int // points de sécurité graves : pastille
}

// OngletsSecurite : Points de sécurité, Flux bloqués et CrowdSec, réunis sous
// Cybersécurité. Compte « Lecture seule » : Flux bloqués seulement, sans onglet.
func (p Page) OngletsSecurite() []ongletPage {
	if !p.Admin {
		return nil
	}
	l := []ongletPage{{Titre: "Points de sécurité", Href: "/cybersecurity", Actif: p.Menu == "cyber", Graves: p.NbCyber},
		{Titre: "Flux bloqués", Href: "/blocked-flows", Actif: p.Menu == "flux"}}
	if p.Crowdsec || p.Menu == "crowdsec" {
		l = append(l, ongletPage{Titre: "CrowdSec", Href: cheminCrowdsec, Actif: p.Menu == "crowdsec"})
	}
	return l
}

// OngletsLogs : les lignes de logs et Explorer (administrateurs, si activé).
func (p Page) OngletsLogs() []ongletPage {
	if !p.Admin || !p.Explorer {
		return nil
	}
	return []ongletPage{{Titre: "Lignes de logs", Href: "/logs", Actif: p.Menu == "logs"},
		{Titre: "Explorer les mesures", Href: "/explorer", Actif: p.Menu == "explorer"}}
}

// sansRetirees : la liste sans les entrées sorties du menu.
func sansRetirees(l []string) []string {
	return slices.DeleteFunc(slices.Clone(l), func(c string) bool { return slices.Contains(entreesRetirees, c) })
}

// basDefaut : raccourcis de la barre du bas du téléphone.
var basDefaut = []string{"accueil", "alertes", "machines", "logs"}

func entreeParCle(cle string) (entreeMenu, bool) {
	for _, e := range entreesMenu {
		if e.Cle == cle {
			return e, true
		}
	}
	return entreeMenu{}, false
}

// prefMode : menu d'un mode (ordinateur ou téléphone).
type prefMode struct {
	Ordre  []string `json:"ordre,omitempty"`  // clés dans l'ordre voulu (les absentes suivent, ordre par défaut)
	Caches []string `json:"caches,omitempty"` // clés masquées
	Bas    []string `json:"bas,omitempty"`    // téléphone : raccourcis de la barre du bas (1 à 4)
}

// prefMenu : document gardé dans utilisateurs.menu.
type prefMenu struct {
	Ordi prefMode `json:"ordi"`
	Tel  prefMode `json:"tel"`
	// Accueil : disposition de la vue d'ensemble (SPEC § 83).
	Accueil prefAccueil `json:"accueil,omitempty"`
}

func lirePrefMenu(s string) prefMenu {
	var p prefMenu
	if s != "" {
		_ = json.Unmarshal([]byte(s), &p) // illisible : menu par défaut
	}
	return p
}

// rangs : rang de chaque clé (ordre voulu, puis les autres). Une entrée
// absente de l'ordre gardé (page arrivée après) se range derrière celle qui
// la précède d'habitude dans son groupe, pas à la fin (SPEC § 416, § 424).
func (m prefMode) rangs() map[string]int {
	var liste []string
	for _, c := range m.Ordre {
		if _, ok := entreeParCle(c); ok && !slices.Contains(liste, c) {
			liste = append(liste, c)
		}
	}
	for i, e := range entreesMenu {
		if slices.Contains(liste, e.Cle) {
			continue
		}
		ou := len(liste)
		if i > 0 && entreesMenu[i-1].Groupe == e.Groupe {
			ou = slices.Index(liste, entreesMenu[i-1].Cle) + 1 // déjà dans la liste
		}
		liste = slices.Insert(liste, ou, e.Cle)
	}
	r := make(map[string]int, len(liste))
	for i, c := range liste {
		r[c] = i
	}
	return r
}

func (m prefMode) cache(cle string) bool {
	for _, c := range m.Caches {
		if c == cle {
			return true
		}
	}
	return false
}

// elementMenu : ce que le gabarit affiche (lien, ou titre de groupe).
type elementMenu struct {
	Titre  string // titre de groupe (sinon : lien)
	Icone  string // icône du groupe
	Ouvert bool   // groupe déplié au départ
	Lien   lienMenu
	Classe string // o-N t-N, cache-o, cache-t, fixe
	Cle    string
}

// construireMenu : entrées du menu de gauche (les deux ordres) et barre du bas.
func construireMenu(p *Page, u auth.Utilisateur) {
	pref := lirePrefMenu(u.Menu)
	ro, rt := pref.Ordi.rangs(), pref.Tel.rangs()
	// Rang dans le groupe → classe d'ordre : le groupe g va de g×18 (titre) à
	// g×18+17. Classe g-N : groupe de l'entrée (repli).
	for g, groupe := range groupesMenu {
		var dansGroupe []entreeMenu
		for _, e := range entreesMenu {
			if e.Groupe == g && (!e.Admin || p.Admin) && p.optionActive(e.Option) && p.permis(e.Cle) {
				dansGroupe = append(dansGroupe, e)
			}
		}
		if len(dansGroupe) == 0 {
			continue // groupe vide (modules masqués, compte limité) : pas de titre seul
		}
		// Une seule page (compte limité à un site) : accès direct, sans groupe.
		direct := groupe.Titre == "" || len(dansGroupe) == 1
		gc := " g-" + strconv.Itoa(g)
		po, pt := positions(dansGroupe, ro), positions(dansGroupe, rt)
		var liens []elementMenu
		enCours, vuO, vuT := false, false, false
		for _, e := range dansGroupe {
			cl := fmtOrdre(g*pasGroupe+1+po[e.Cle], g*pasGroupe+1+pt[e.Cle]) + gc
			if !direct {
				cl += " sous-entree"
			}
			if !e.Fixe && pref.Ordi.cache(e.Cle) {
				cl += " cache-o"
			} else {
				vuO = true
			}
			if !e.Fixe && pref.Tel.cache(e.Cle) {
				cl += " cache-t"
			} else {
				vuT = true
			}
			if e.Fixe {
				cl += " fixe"
			}
			enCours = enCours || p.menuDe() == e.Cle
			liens = append(liens, elementMenu{Lien: p.lienDe(e), Classe: cl, Cle: e.Cle})
		}
		if !direct {
			cl := fmtOrdre(g*pasGroupe, g*pasGroupe) + gc
			if enCours {
				cl += " en-cours"
			}
			if !vuO { // toutes ses pages sont masquées : le titre aussi
				cl += " cache-o"
			}
			if !vuT {
				cl += " cache-t"
			}
			ouvert := groupe.Ouvert || enCours
			if !ouvert {
				p.MenuPlies += " plie-g-" + strconv.Itoa(g)
			}
			p.MenuElements = append(p.MenuElements, elementMenu{Titre: groupe.Titre, Icone: groupe.Icone, Ouvert: ouvert, Classe: cl, Cle: "g-" + strconv.Itoa(g)})
		}
		p.MenuElements = append(p.MenuElements, liens...)
	}
	bas := sansRetirees(pref.Tel.Bas)
	if len(bas) == 0 {
		bas = basDefaut
	}
	for _, c := range bas {
		if e, ok := entreeParCle(c); ok && (!e.Admin || p.Admin) && p.optionActive(e.Option) && p.permis(e.Cle) {
			p.MenuBas = append(p.MenuBas, p.lienDe(e))
		}
	}
	p.MenuBasCles = bas
}

// menuLimite : entrées du menu d'un compte limité à un site ou à un groupe
// (SPEC § 176) ; les autres pages lui sont refusées.
var menuLimite = map[string]bool{"machines": true, "alertes": true, "logs": true}

// permis : entrée montrée à ce compte.
func (p *Page) permis(cle string) bool { return !p.Limite || menuLimite[cle] }

// positions : rang de chaque entrée à l'intérieur de son groupe.
func positions(es []entreeMenu, rangs map[string]int) map[string]int {
	tri := append([]entreeMenu(nil), es...)
	for i := 1; i < len(tri); i++ { // tri par insertion : une dizaine d'entrées
		for j := i; j > 0 && rangs[tri[j].Cle] < rangs[tri[j-1].Cle]; j-- {
			tri[j], tri[j-1] = tri[j-1], tri[j]
		}
	}
	out := map[string]int{}
	for i, e := range tri {
		out[e.Cle] = i
	}
	return out
}

func fmtOrdre(o, t int) string { return "o-" + strconv.Itoa(o) + " t-" + strconv.Itoa(t) }

// lienDe : lien du menu avec son compteur.
func (p *Page) lienDe(e entreeMenu) lienMenu {
	l := lienMenu{Href: e.Href, Icone: e.Icone, Libelle: e.Libelle, Cle: e.Cle, Court: e.Libelle, Actif: p.menuDe() == e.Cle}
	if e.Cle == "cyber" && !p.Admin { // la seule des trois pages ouverte à ce compte
		l.Href, l.Icone, l.Libelle, l.Court = "/blocked-flows", "attention", "Flux bloqués", "Flux"
		return l
	}
	if e.Court != "" {
		l.Court = e.Court
	}
	switch e.Cle {
	case "machines":
		l.Compteur, l.ClasseCompteur, l.AideCompteur = p.NbAValider, "attention", "Machines où l'agent a trouvé quelque chose de nouveau à surveiller"
	case "conteneurs":
		l.Compteur, l.ClasseCompteur, l.AideCompteur = p.NbConteneurs, "attention", "Conteneurs non sains ou arrêtés alors qu'ils devraient redémarrer"
	case "sondes":
		l.Compteur = p.NbSondes
	case "taches":
		l.Compteur, l.AideCompteur = p.NbTaches, "Tâches suivies en échec ou en retard"
	case "sauvegardes":
		l.Compteur, l.AideCompteur = p.NbSauvegardes, "Sauvegardes en échec, en retard ou inhabituelles"
	case "alertes":
		l.Compteur, l.ClasseCompteur = p.NbAlertes, p.ClasseAlertes
	case "cyber":
		l.Compteur, l.AideCompteur = p.NbCyber, "Points de sécurité graves à traiter"
	case "sante":
		l.Compteur, l.ClasseCompteur, l.AideCompteur = p.NbSante, "attention", "Services de Mirador à regarder"
	}
	return l
}

// --- Compteurs du menu à jour (SPEC § 221) -----------------------------------
// Avant : les compteurs du menu (alertes, machines, conteneurs, sondes,
// tâches, santé) n'étaient calculés qu'à l'affichage de la page ; une page
// restée ouverte gardait des chiffres périmés. Le script redemande ce petit
// JSON toutes les 30 s (onglet visible seulement) et met à jour les pastilles
// du menu de gauche et de la barre du bas, sans recharger la page.

// cheminCompteursMenu : adresse lue par le script (03-auto-refresh.js).
// Requête de fond : elle ne compte pas comme une activité (voir protegerP),
// sinon un onglet oublié garderait la session ouverte pour toujours.
const cheminCompteursMenu = "/fragments/menu"

// clesCompteurs : entrées du menu qui portent un compteur (voir lienDe).
var clesCompteurs = []string{"machines", "conteneurs", "sondes", "taches", "sauvegardes", "alertes", "cyber", "sante"}

// compteurMenu : une pastille. N = 0 : pas de pastille.
type compteurMenu struct {
	N      int    `json:"n"`
	Classe string `json:"classe,omitempty"` // vide (rouge) ou « attention » (orange)
	Aide   string `json:"aide,omitempty"`   // bulle d'aide, déjà traduite
}

// compteursMenu : GET /fragments/menu → {"alertes":{"n":2,"classe":""},…}.
// Mêmes calculs que la page (remplirCompteurs, lienDe). Compte limité :
// seulement « alertes » (les autres entrées ne sont pas dans son menu).
func (c *Console) compteursMenu(q *req) {
	p := Page{Admin: q.admin()}
	c.remplirCompteurs(q, &p)
	out := make(map[string]compteurMenu, len(clesCompteurs))
	for _, cle := range clesCompteurs {
		if p.Limite && cle != "alertes" {
			continue // compte limité : aucun compteur du parc (remplirCompteurs)
		}
		e, _ := entreeParCle(cle)
		l := p.lienDe(e)
		out[cle] = compteurMenu{N: l.Compteur, Classe: l.ClasseCompteur, Aide: q.T(l.AideCompteur)}
	}
	h := q.w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	_ = json.NewEncoder(q.w).Encode(out)
}

// demandeMenu : envoi du mode édition (mirador.js).
type demandeMenu struct {
	Mode   string   `json:"mode"` // ordi ou tel
	Defaut bool     `json:"defaut"`
	Ordre  []string `json:"ordre"`
	Caches []string `json:"caches"`
	Bas    []string `json:"bas"`
}

// verifierMenu : clés connues, sans doublon ; entrées fixes jamais masquées ;
// barre du bas : 1 à 4 raccourcis.
func verifierMenu(d demandeMenu) (prefMode, error) {
	var m prefMode
	vus := map[string]bool{}
	// Page ouverte avant la mise à jour : elle envoie encore les entrées retirées.
	d.Ordre, d.Caches = sansRetirees(d.Ordre), sansRetirees(d.Caches)
	if bas := sansRetirees(d.Bas); len(bas) > 0 || len(d.Bas) == 0 {
		d.Bas = bas
	} else {
		d.Bas = nil // que des entrées retirées : barre par défaut
	}
	for _, c := range d.Ordre {
		if _, ok := entreeParCle(c); !ok || vus[c] {
			return m, errors.New("entrée de menu inconnue ou en double")
		}
		vus[c] = true
		m.Ordre = append(m.Ordre, c)
	}
	for _, c := range d.Caches {
		e, ok := entreeParCle(c)
		if !ok {
			return m, errors.New("entrée de menu inconnue")
		}
		if e.Fixe {
			return m, fmt.Errorf("%s ne peut pas être masqué", e.Libelle)
		}
		m.Caches = append(m.Caches, c)
	}
	if d.Mode == "tel" && d.Bas != nil {
		if len(d.Bas) < 1 || len(d.Bas) > 4 {
			return m, errors.New("barre du bas : 1 à 4 raccourcis")
		}
		vb := map[string]bool{}
		for _, c := range d.Bas {
			if _, ok := entreeParCle(c); !ok || vb[c] {
				return m, errors.New("raccourci inconnu ou en double")
			}
			vb[c] = true
			m.Bas = append(m.Bas, c)
		}
	}
	return m, nil
}

// postMenu : enregistre le menu d'un mode (JSON envoyé par « Terminé »).
func (c *Console) postMenu(q *req) {
	var d demandeMenu
	if err := json.NewDecoder(io.LimitReader(q.r.Body, 8192)).Decode(&d); err != nil || (d.Mode != "ordi" && d.Mode != "tel") {
		http.Error(q.w, q.T("demande illisible"), http.StatusBadRequest)
		return
	}
	pref := lirePrefMenu(q.u.Menu)
	var m prefMode
	if !d.Defaut {
		var err error
		if m, err = verifierMenu(d); err != nil {
			http.Error(q.w, q.T(err.Error()), http.StatusBadRequest)
			return
		}
	}
	if d.Mode == "ordi" {
		pref.Ordi = m
	} else {
		pref.Tel = m
	}
	b, _ := json.Marshal(pref)
	texte := string(b)
	if pref.Ordi.vide() && pref.Tel.vide() && pref.Accueil.Ordi.vide() && pref.Accueil.Tel.vide() {
		texte = ""
	}
	if err := auth.DefinirMenu(q.r.Context(), c.db, q.u.ID, texte); err != nil {
		http.Error(q.w, q.T(err.Error()), http.StatusBadRequest)
		return
	}
	c.oublierComptes()
	q.w.WriteHeader(http.StatusNoContent)
}

func (m prefMode) vide() bool { return len(m.Ordre) == 0 && len(m.Caches) == 0 && len(m.Bas) == 0 }

// optionActive : entrée sans option, ou option activée dans les réglages.
func (p *Page) optionActive(option string) bool {
	switch option {
	case "ipam":
		return p.Ipam
	case "mail":
		return p.Mail
	case "tunnels":
		return p.Tunnels
	case "bases":
		return p.Bases
	case "energie":
		return p.Energie
	case "docker", "bande_passante", "schema", "trafic_web", "sauvegardes": // modules masquables (SPEC § 167, § 214, § 219, § 236.9)
		return !p.Caches[option]
	}
	return option == ""
}
