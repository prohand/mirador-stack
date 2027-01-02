// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
)

// Interface en anglais (SPEC § 159) : pages Machines, Ajouter une machine
// et Conteneurs. Le compte choisit l'anglais ; titres, boutons et textes
// calculés par le serveur (raison d'un conteneur, cases) sont traduits.
func TestAnglaisMachines(t *testing.T) {
	b := nouveauBanc(t)
	c := func(nom string, extra ...string) []string {
		return append([]string{"instance", "web1", "name", nom, "project", "site"}, extra...)
	}
	serie := func(nom string, etq []string) []string { return append([]string{"__name__", nom}, etq...) }
	b.metriquesSimulees(t, []serieTest{
		{serie("node_docker_container_running", c("appli", "state", "running", "restart_policy", "always")), constante(1)},
		{serie("node_docker_container_healthy", c("appli")), constante(0)},
		{serie("node_docker_container_health_info", c("appli", "sortie", "connexion refusée", "code", "1")), constante(1)},
	})
	b.machinesApprouvees(t, "web1")
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	if _, _, h := b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/machines"}}); h.Get("Location") != "/machines" {
		t.Fatalf("choix de l'anglais : %q", h.Get("Location"))
	}
	verifier := func(page string, attendus, absents []string) {
		t.Helper()
		_, corps, _ := b.get(cl, page)
		for _, a := range attendus {
			if !strings.Contains(corps, a) {
				t.Errorf("%s : %q absent", page, a)
			}
		}
		for _, a := range absents {
			if i := strings.Index(corps, a); i >= 0 {
				t.Errorf("%s : %q encore en français : …%s…", page, a, corps[max(0, i-80):min(len(corps), i+80)])
			}
		}
	}
	verifier("/machines",
		[]string{`<html lang="en"`, "</span>Machines</h1>", "+ Add a machine", "Online", "Needs attention", "By site", "Tiles", "Search"},
		[]string{"Ajouter une machine", "En ligne", "À regarder", "Par site", "Tuiles", ">Chercher<"})
	verifier("/machines/add",
		[]string{"</span>Add a machine</h1>", "Linux, Windows or FreeBSD machine", "LAN collector", "Agentless device", "Create the install command"},
		[]string{"</span>Ajouter une machine</h1>", "Machine Linux", "Collecteur du LAN", "Créer la commande"})
	verifier("/containers",
		[]string{`</span>Containers</h1>`, "1 container to check", "unhealthy, health check failing", "Running", "Unhealthy", "<th>Health</th>"},
		[]string{"</span>Conteneurs</h1>", "à regarder", "non sain, test", ">Non sain<", "En marche", "<th>Santé</th>"})
}
