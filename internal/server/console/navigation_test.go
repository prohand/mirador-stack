// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Fil d'Ariane (SPEC § 193) : étapes au-dessus de la page, d'après
// l'adresse ; rien sur les pages du menu ni sur les onglets.
func TestFilAriane(t *testing.T) {
	b := nouveauBanc(t)
	fil := func(chemin string, limite bool) string {
		q := &req{r: httptest.NewRequest("GET", chemin, nil), l: i18n.FR}
		var s []string
		for _, f := range b.c.filAriane(q, limite) {
			s = append(s, f.Titre+"="+f.Lien)
		}
		return strings.Join(s, " › ")
	}
	for chemin, attendu := range map[string]string{
		"/":                                 "",
		"/machines":                         "",
		"/settings":                         "",
		"/settings/agents":                  "", // onglet de Machines
		"/rules/new":                        "", // onglet de Règles
		"/machines/web1":                    "Machines=/machines",
		"/machines/add":                     "Machines=/machines",
		"/machines/web1/detail/cpu":         "Machines=/machines › web1=/machines/web1",
		"/machines/mirador-server/detail/x": "Machines=/machines › mirador-server=/mirador-health",
		"/alerts/12":                        "Alertes=/alerts",
		"/incidents/3":                      "Alertes=/alerts › Incidents=/incidents",
		"/deliveries/9":                     "Alertes=/alerts › Envois=/deliveries",
		"/containers/vm%20docker/appli":     "Machines=/machines › Conteneurs=/containers › vm docker=/machines/vm%20docker",
		"/rules/edit/AgentMuet":             "Règles=/rules",
		"/rules/except/AgentMuet":           "Règles=/rules › Agent muet=/rules/edit/AgentMuet",
		"/tasks/error":                      "Machines=/machines › Tâches planifiées=/tasks",
		"/templates/new":                    "Machines=/machines › Modèles de surveillance=/templates",
		"/settings/server":                  "Réglages=/settings",
		"/settings/notifications/templates": "Réglages=/settings › Notifications=/settings/notifications",
		"/settings/olvid/install":           "Réglages=/settings › Notifications=/settings/notifications",
		"/ipam/subnet":                      "IPAM=/ipam",
		"/blocked-flows":                    "", // page du menu (SPEC § 452)
		"/items":                            "Machines=/machines",
		"/users":                            "Réglages=/settings",
		"/security":                         "Réglages=/settings",
		"/audit":                            "Réglages=/settings",
		"/dashboards/inconnu/edit":          "Tableaux=/dashboards › inconnu=/dashboards/inconnu",
	} {
		if g := fil(chemin, false); g != attendu {
			t.Errorf("fil de %s = %q, attendu %q", chemin, g, attendu)
		}
	}
	// Compte limité : seulement ce qu'il peut ouvrir.
	for chemin, attendu := range map[string]string{
		"/containers/web1/appli":    "Machines=/machines › web1=/machines/web1",
		"/incidents/3":              "Alertes=/alerts",
		"/machines/web1/detail/cpu": "Machines=/machines › web1=/machines/web1",
		"/settings/server":          "",
		"/blocked-flows":            "",
	} {
		if g := fil(chemin, true); g != attendu {
			t.Errorf("fil (compte limité) de %s = %q, attendu %q", chemin, g, attendu)
		}
	}
}

// Pages : fil affiché, anciens « ← … » retirés, titre de règle lisible,
// Ctrl+K complet (SPEC § 193).
func TestNavigationPages(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	var muet alertes.Regle
	for _, r := range alertes.ReglesMirador() {
		if r.Nom == "AgentMuet" {
			muet = r
		}
	}
	if _, err := alertes.Enregistrer(t.Context(), b.db, []alertes.Regle{muet}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, "/rules/edit/AgentMuet")
	for _, attendu := range []string{`<nav class="fil-ariane"`, `<a href="/rules">Règles</a>`,
		`</span>Agent muet <small class="doux">AgentMuet</small></h1>`, "<title>Agent muet — Mirador</title>"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page d'une règle : %q absent", attendu)
		}
	}
	_, corps, _ = b.get(c, "/machines/add")
	if !strings.Contains(corps, `<a href="/machines">Machines</a>`) || strings.Contains(corps, "← Machines") {
		t.Error("Ajouter une machine : fil absent ou ancien lien « ← Machines » resté")
	}
	if _, corps, _ = b.get(c, "/machines"); strings.Contains(corps, `class="fil-ariane"`) {
		t.Error("fil d'Ariane sur une page du menu")
	}
	// Ctrl+K : réglages, modèles, audit, règles par leur libellé, ajout.
	_, brut, _ := b.get(c, "/data/goto")
	var ds []destination
	if err := json.Unmarshal([]byte(brut), &ds); err != nil {
		t.Fatal(err)
	}
	vus := map[string]string{}
	for _, d := range ds {
		vus[d.Lien] = d.Genre + " " + d.Titre
	}
	for lien, attendu := range map[string]string{
		"/settings":             "Page Réglages",
		"/settings/server":      "Réglage Mise à jour du serveur",
		"/settings/sso":         "Réglage Connexion unique",
		"/templates":            "Page Modèles de surveillance",
		"/audit":                "Réglage Journal d'audit",
		"/machines/add":         "Action Ajouter une machine",
		"/rules/edit/AgentMuet": "Règle Agent muet · AgentMuet",
	} {
		if vus[lien] != attendu {
			t.Errorf("Ctrl+K %s : %q, attendu %q", lien, vus[lien], attendu)
		}
	}
	if _, ok := vus["/settings/olvid"]; ok {
		t.Error("Ctrl+K : Olvid proposé alors qu'il n'est pas activé")
	}
}
