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
		{"/bandwidth", []string{"Bandwidth", "Consumers", "By address"}, []string{"Bande passante", "Consommateurs", "Par adresse"}},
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
	b.post(cl, "/settings/interface/modules", url.Values{"csrf": {b.csrf(cl, "/settings/interface")}, "module_trafic_web": {"1"}})
	_, c, _ := b.get(cl, "/web-traffic")
	if i := strings.Index(c, "<main>"); i >= 0 {
		c = c[i:]
	}
	for _, a := range []string{"Web traffic", "Requests per minute", "Sources found", "no read access", "Erase web traffic data", "Server errors (5xx)"} {
		if !strings.Contains(c, a) {
			t.Errorf("%q absent", a)
		}
	}
	for _, a := range []string{"Requêtes", "Sources trouvées", "Effacer", "pas le droit", "Erreurs serveur", "reçu", "médiane", "pointe"} {
		if i := strings.Index(c, a); i >= 0 {
			t.Errorf("français restant %q (…%s…)", a, c[max(0, i-80):min(len(c), i+len(a)+20)])
		}
	}
}
