// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Titres et boutons d'une page : là où un reste de français se voit le plus.
var reTitreBouton = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>|<button[^>]*>(.*?)</button>`)

// Mots français qui ne doivent plus paraître dans les titres et boutons.
var motsFrancais = []string{"Règle", "règle", "Désactiver", "Activer", "Supprimer", "Enregistrer",
	"Ajouter", "Annuler", "Poser", "Importer", "Retirer", "Silences et", "Filtrer", "Alertes"}

// TestPagesAlertesEnAnglais : pages des règles, des silences et des alertes
// affichées en anglais une fois la langue choisie dans « Mon compte ».
func TestPagesAlertesEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/rules"}})
	pages := map[string][]string{
		"/rules":  {`<html lang="en"`, "Alert rules", "Search a rule (name, expression)", "Groups without alerts or errors are collapsed."},
		"/mute":   {`<html lang="en"`, "Silences and maintenance", "Comment"},
		"/alerts": {`<html lang="en"`, "Alerts", "Filter"},
	}
	for chemin, attendus := range pages {
		_, c, _ := b.get(cl, chemin)
		for _, a := range attendus {
			if !strings.Contains(c, a) {
				t.Errorf("%s : %q absent", chemin, a)
			}
		}
		for _, m := range reTitreBouton.FindAllStringSubmatch(c, -1) {
			texte := m[1] + m[2]
			for _, mot := range motsFrancais {
				if strings.Contains(texte, mot) {
					t.Errorf("%s : français restant %q dans %q", chemin, mot, texte)
				}
			}
		}
	}
	// Retour en français : rien ne change.
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"fr"}, "retour": {"/rules"}})
	if _, c, _ := b.get(cl, "/rules"); !strings.Contains(c, "Règles d&#39;alerte") {
		t.Error("français attendu après retour")
	}
}

// TestResumesReglesEnAnglais : résumés des règles fournies, une fois les
// valeurs remplies, traduits par les modèles du catalogue.
func TestResumesReglesEnAnglais(t *testing.T) {
	for fr, en := range map[string]string{
		"Sonde web-accueil en échec (https://exemple.org)": "Probe web-accueil failed (https://exemple.org)",
		"Service nginx.service en échec sur web1":          "Service nginx.service failed on web1",
		"Le conteneur Docker 'x' ne répond pas":            "Le conteneur Docker 'x' ne répond pas", // inconnu : laissé tel quel
		"Ping de box lent : 120 ms (depuis web1)":          "Ping to box slow: 120 ms (from web1)",
		"Processus tué (manque de mémoire)":                "Process killed (out of memory)",
		"Disque sda occupé à plus de 90 % sur pve1":        "Disk sda busy over 90 % on pve1",
	} {
		if got := i18n.Message(i18n.EN, fr); got != en {
			t.Errorf("Message(%q) = %q, attendu %q", fr, got, en)
		}
	}
}
