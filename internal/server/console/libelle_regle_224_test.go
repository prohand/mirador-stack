// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "testing"

// SPEC § 224.7 et § 224.8 : noms de groupes de règles lisibles, onglets des
// réglages en deux niveaux.
func TestGroupesLisibles(t *testing.T) {
	for g, attendu := range map[string]string{"modele_linux": "Linux", "hebergement": "Hébergement", "hote": "Hôte", "perso": "Perso", "sources_muettes": "Sources muettes", "mes_regles": "Mes regles", "unifi": "UniFi", "entrants": "Alertes reçues", "modele_inconnu_x": "Inconnu x"} {
		if v := groupeRegle(g); v != attendu {
			t.Errorf("groupeRegle(%q) = %q, attendu %q", g, v, attendu)
		}
	}
	if !groupeDeModele("modele_linux") || groupeDeModele("hote") {
		t.Error("groupeDeModele")
	}
	o := ongletsReglagesDe("ipam", false, true)
	if len(o.Groupes) != 6 || o.Groupes[5].Cle != "actif" || o.Groupes[0].Href != cheminFonctions || o.Groupes[1].Href != "/settings/notifications" {
		t.Errorf("groupes : %+v", o.Groupes)
	}
	if len(o.Pages) != 3 || o.Pages[1].Cle != "ipam" {
		t.Errorf("pages du groupe Inventaire : %+v", o.Pages)
	}
	// Olvid seulement si le canal est activé.
	for _, x := range ongletsReglagesDe("notifications", false, true).Pages {
		if x.Cle == "olvid" {
			t.Error("Olvid affiché sans le canal")
		}
	}
	// Notifications, Page de statut, Domotique (SPEC § 555), Olvid.
	if len(ongletsReglagesDe("notifications", true, true).Pages) != 4 {
		t.Error("Olvid absent avec le canal")
	}
	// Toutes les sections ont un groupe connu.
	for _, x := range sectionsReglages {
		ok := false
		for _, g := range groupesReglages {
			ok = ok || g == x.Groupe
		}
		if !ok {
			t.Errorf("section %s sans groupe", x.Cle)
		}
	}
	if nomFichier("/etc/ssl/local/imprimante.crt") != "imprimante.crt" || nomFichier("exemple.fr") != "exemple.fr" {
		t.Error("nomFichier")
	}
}
