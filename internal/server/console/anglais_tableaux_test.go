// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
)

// Pages des tableaux, des modèles et des sondes en anglais (SPEC § 159) :
// textes fixes, titres des tableaux et des modèles fournis traduits à
// l'affichage ; plus de français visible dans les titres et les boutons.
func TestTableauxEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, _, h := b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/dashboards"}})
	if !strings.Contains(h.Get("Set-Cookie"), "mirador_langue=en") {
		t.Fatalf("choix de la langue : %q", h.Get("Set-Cookie"))
	}
	pages := map[string]struct{ oui, non []string }{
		"/dashboards": {
			oui: []string{"</span>Dashboards</h1>", "New dashboard", "Import", "Suggested by Mirador", "Linux servers"},
			non: []string{"Tableaux</h1>", "Nouveau tableau", "Proposés par Mirador", "Serveurs Linux"},
		},
		"/templates": {
			oui: []string{"</span>Monitoring templates</h1>", "Physical machine", "Custom templates", "New template"},
			non: []string{"Modèles de surveillance", "Machine physique", "Modèles personnels", "Nouveau modèle"},
		},
		"/probes?ajout=1": {
			oui: []string{"</span>Add a probe</h1>", "From a machine", "Web page", "TCP port"},
			non: []string{"Ajouter une sonde", "Depuis une machine", "Page web", "Port TCP"},
		},
		"/items": {
			oui: []string{`</span>Items</h1>`, "Collectors", "Filter", "name, state, machine…"},
			non: []string{`</span>Éléments</h1>`, "Collecteurs", "Filtrer"},
		},
	}
	for chemin, p := range pages {
		_, c, _ := b.get(cl, chemin)
		for _, x := range p.oui {
			if !strings.Contains(c, x) {
				t.Errorf("%s : %q absent", chemin, x)
			}
		}
		for _, x := range p.non {
			if strings.Contains(c, x) {
				t.Errorf("%s : %q encore en français", chemin, x)
			}
		}
	}
	// Un tableau fourni, ouvert en aperçu : titre et rangées traduits.
	_, c, _ := b.get(cl, "/dashboards/serveurs-linux")
	for _, x := range []string{"Linux servers", "Install this dashboard", "Fleet status"} {
		if !strings.Contains(c, x) {
			t.Errorf("aperçu du tableau : %q absent", x)
		}
	}
	for _, x := range []string{"Serveurs Linux", "Installer ce tableau", "État du parc"} {
		if strings.Contains(c, x) {
			t.Errorf("aperçu du tableau : %q encore en français", x)
		}
	}
}
