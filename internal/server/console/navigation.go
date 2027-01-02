// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"strings"
)

// Fil d'Ariane (SPEC § 193) : en haut de chaque page de détail, les pages
// « au-dessus » de celle affichée (« Alertes › Incidents », « Réglages ›
// Notifications »), au même endroit partout. Remplace les liens « ← … »
// posés à la main sur quelques pages seulement.
//
// Calculé d'après l'adresse, sans lecture en base (sauf le titre d'un
// tableau de bord, en mémoire). Les pages du menu et celles qui ont déjà
// une barre d'onglets du même niveau (Silences, Envois, Mises à jour des
// agents…) n'en ont pas.

// lienMachine : page d'une machine ; le serveur lui-même mène à « Santé de
// mirador » (il n'a pas de fiche machine).
func lienMachine(nom string) string {
	if nom == instanceServeur {
		return "/mirador-health"
	}
	return "/machines/" + url.PathEscape(nom)
}

// lienFil : une étape du fil.
type lienFil struct {
	Titre string
	Lien  string
}

// filAriane : étapes au-dessus de la page demandée (vide : pas de fil).
// limite : compte limité à un site ou un groupe (SPEC § 176) : seules les
// étapes qu'il peut ouvrir (machines, alertes, logs) sont gardées.
func (c *Console) filAriane(q *req, limite bool) []lienFil {
	switch q.r.URL.Path { // rangées sous une autre entrée du menu (SPEC § 452)
	case "/items":
		return []lienFil{{q.T("Machines"), "/machines"}}
	case "/users", "/security", "/audit":
		return []lienFil{{q.T("Réglages"), "/settings"}}
	}
	if q.r.URL.Path == "/address" { // page d'une adresse IP (SPEC § 349)
		return []lienFil{{q.T("Cybersécurité"), "/cybersecurity"}}
	}
	// Une machine ou une personne de Cybersécurité (SPEC § 597).
	if v := q.r.URL.Query(); q.r.URL.Path == "/cybersecurity" {
		switch vue := v.Get("vue"); {
		case vue == "machines" && v.Get("machine") != "":
			return []lienFil{{q.T("Cybersécurité"), "/cybersecurity"}, {q.T("Machines"), "/cybersecurity?vue=machines"}}
		case vue == "personnes" && v.Get("personne") != "":
			return []lienFil{{q.T("Cybersécurité"), "/cybersecurity"}, {q.T("Personnes"), "/cybersecurity?vue=personnes"}}
		}
		return nil
	}
	// « Ajouter une sonde » (/probes?ajout=1, ou réaffichée après un refus
	// de POST /probes) : fil « Sondes › », comme « Machines › » au-dessus
	// de « Ajouter une machine » (SPEC § 264).
	if v := q.r.URL.Query(); q.r.URL.Path == "/probes" && (q.r.Method == http.MethodPost || v.Get("ajout") != "" || v.Get("quoi") != "" || v.Get("ajouter") != "") {
		return []lienFil{{q.T("Sondes"), "/probes"}}
	}
	// « Ajouter une tâche » (/tasks?ajout=1, ou après « Créer » : POST
	// action=creer) : fil « Machines › Tâches planifiées › » (SPEC § 266).
	if v := q.r.URL.Query(); q.r.URL.Path == "/tasks" && ((q.r.Method == http.MethodPost && q.r.PostFormValue("action") == "creer") || v.Get("ajout") != "" || v.Get("quoi") != "") {
		return []lienFil{{q.T("Machines"), "/machines"}, {q.T("Tâches planifiées"), "/tasks"}}
	}
	s := strings.Split(strings.Trim(q.r.URL.Path, "/"), "/")
	if len(s) < 2 {
		return nil // page du menu (ou accueil)
	}
	l := func(titre, lien string) lienFil { return lienFil{q.T(titre), lien} }
	machine := func(nom string) lienFil { return lienFil{nom, lienMachine(nom)} }
	var fil []lienFil
	switch s[0] {
	case "machines":
		fil = []lienFil{l("Machines", "/machines")}
		// Sous-pages d'une machine : détail, modèle, vérification.
		if len(s) >= 3 && s[1] != "add" && s[1] != "msi" {
			fil = append(fil, machine(s[1]))
		}
	case "alerts":
		fil = []lienFil{l("Alertes", "/alerts")}
	case "incidents":
		fil = []lienFil{l("Alertes", "/alerts"), l("Incidents", "/incidents")}
	case "deliveries":
		fil = []lienFil{l("Alertes", "/alerts"), l("Envois", "/deliveries")}
	case "containers":
		// Conteneurs, Applications, Tâches : rangées sous Machines dans le
		// menu (SPEC § 226.8), le fil suit le même ordre (226.9).
		if len(s) == 2 && s[1] == "space" { // onglet de Conteneurs (SPEC § 622)
			return nil
		}
		fil = []lienFil{l("Machines", "/machines"), l("Conteneurs", "/containers")}
		if len(s) >= 3 {
			fil = append(fil, machine(s[1])) // la machine du conteneur
		}
	case "applications":
		fil = []lienFil{l("Machines", "/machines"), l("Applications", "/applications")}
	case "domains": // fiche d'un domaine (SPEC § 595)
		fil = []lienFil{l("Domaines", "/domains")}
	case "probes":
		fil = []lienFil{l("Sondes", "/probes")}
	case "tasks":
		fil = []lienFil{l("Machines", "/machines"), l("Tâches planifiées", "/tasks")}
	case "rules":
		switch s[1] {
		case "edit": // une règle (sans onglets : SPEC § 227.2)
			fil = []lienFil{l("Règles", "/rules")}
		case "except": // machines exclues : Règles › la règle
			fil = []lienFil{l("Règles", "/rules")}
			if len(s) >= 3 {
				fil = append(fil, lienFil{q.T(libelleRegle(s[2])), "/rules/edit/" + url.PathEscape(s[2])})
			}
		}
	case "dashboards":
		fil = []lienFil{l("Tableaux", "/dashboards")}
		if len(s) >= 3 { // modifier, supprimer, étiquettes, panneau
			titre := s[1]
			if t := c.tableau(s[1]); t != nil {
				titre = t.Titre
				if c.origineTableau(t.Nom) != OriginePerso {
					titre = q.T(titre) // tableau livré : titre traduit
				}
			}
			fil = append(fil, lienFil{titre, "/dashboards/" + url.PathEscape(s[1])})
		}
	case "templates":
		fil = []lienFil{l("Machines", "/machines"), l("Modèles de surveillance", "/templates")}
	case "integrations": // webhooks entrants (SPEC § 597)
		fil = []lienFil{l("Intégrations", "/integrations")}
	case "mail":
		fil = []lienFil{l("Messagerie", cheminMail)}
	case "ipam":
		fil = []lienFil{l("IPAM", "/ipam")}
	case "account":
		fil = []lienFil{l("Mon compte", "/account")}
	case "settings":
		if s[1] == "agents" { // onglet de Machines
			return nil
		}
		fil = []lienFil{l("Réglages", "/settings")}
		if (s[1] == "notifications" && len(s) >= 3) || s[1] == "olvid" {
			fil = append(fil, l("Notifications", "/settings/notifications"))
		}
	}
	if limite {
		garde := fil[:0]
		for _, f := range fil {
			if f.Lien == "/machines" || f.Lien == "/alerts" || strings.HasPrefix(f.Lien, "/machines/") {
				garde = append(garde, f)
			}
		}
		fil = garde
	}
	return fil
}
