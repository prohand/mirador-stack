// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
)

// Traduction (demande du 08/12, SPEC § 159) : pages « outils » en anglais.
// Le compte choisit l'anglais, puis chaque page est relue : quelques textes
// anglais attendus, et plus de français dans les titres et les boutons.
func TestPagesOutilsEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/tasks"}})

	pages := []struct {
		chemin            string
		attendus, absents []string
	}{
		{"/tasks", []string{"Scheduled tasks"}, []string{"Tâches planifiées", "Ajouter une tâche"}},
		{"/logs", []string{"Save the search", "Search"}, []string{"Enregistrer la recherche", ">Chercher<"}},
		{"/mirador-health", []string{"mirador health", "Running", "Root helper"}, []string{"Santé de mirador", "Tout va bien", "En marche"}},
		{"/bandwidth", []string{"Bandwidth", "What", "When", "IP addresses", "Proxmox VMs", "How it is measured"}, []string{"Bande passante", "Quoi", "Quand", "Adresses IP", "Comment c'est mesuré"}},
		{"/network-map", []string{"Network map", "Hosting", "Logical (IP, VLAN)", "Hosts"}, []string{"Schéma réseau", "Hébergement", "Sans sauvegarde", "Cliquer sur"}},
	}
	for _, p := range pages {
		_, c, _ := b.get(cl, p.chemin)
		// Contenu de la page seulement : le menu a ses propres traductions.
		if i := strings.Index(c, "<main>"); i >= 0 {
			c = c[i:]
		}
		for _, a := range p.attendus {
			if !strings.Contains(c, a) {
				t.Errorf("%s : %q absent", p.chemin, a)
			}
		}
		for _, a := range p.absents {
			if i := strings.Index(c, a); i >= 0 {
				t.Errorf("%s : français restant %q (…%s…)", p.chemin, a, c[max(0, i-80):min(len(c), i+len(a)+20)])
			}
		}
	}
}

// Trafic web (SPEC § 219) en anglais.
func TestTraficWebEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps", "web1")
	b.metriquesSimulees(t, seriesTraficWebTest())
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/"}})
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}})
	// Trois pages (SPEC § 219.15) : Trafic, Sources, Réglages › Trafic web.
	for chemin, mots := range map[string][]string{
		"/web-traffic":          {"Web traffic", "Requests per minute", "Server errors (5xx)", "1 source to fix", "See the sources"},
		"/web-traffic/sources":  {"Sources found", "no read access", "To fix", "Metrics pages"},
		"/settings/web-traffic": {"Erase web traffic data", "Client addresses", "What is kept"},
	} {
		_, c, _ := b.get(cl, chemin)
		if i := strings.Index(c, "<main>"); i >= 0 {
			c = c[i:]
		}
		for _, a := range mots {
			if !strings.Contains(c, a) {
				t.Errorf("%s : %q absent", chemin, a)
			}
		}
		for _, a := range []string{"Requêtes", "Sources trouvées", "Effacer", "pas le droit", "Erreurs serveur", "reçu", "médiane", "pointe",
			"à corriger", "Corriger", "Voir les sources", "Ce qui est gardé", "Pages de métriques"} {
			if i := strings.Index(c, a); i >= 0 {
				t.Errorf("%s : français restant %q (…%s…)", chemin, a, c[max(0, i-80):min(len(c), i+len(a)+20)])
			}
		}
	}
}
