// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
)

// Page d'une machine en anglais (SPEC § 159) : après le choix de la langue
// dans Mon compte, les titres, boutons et phrases de la page sont en
// anglais, et le français d'origine n'apparaît plus.
func TestMachineEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "apt_upgrades_pending", "instance", "pve1"}, constante(39)},
	})
	b.machinesApprouvees(t, "pve1")
	cl, _ := b.premierAdmin("admin", mdpAdmin)

	// Français par défaut : la page d'origine ne change pas.
	_, fr, _ := b.get(cl, "/machines/pve1")
	for _, attendu := range []string{"Supprimer la machine", "Détails de la machine", "n'envoie que le nombre de paquets (39)"} {
		if !strings.Contains(fr, attendu) {
			t.Errorf("français : %q absent", attendu)
		}
	}

	// Choix de l'anglais, puis la même page.
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/machines/pve1"}})
	_, en, _ := b.get(cl, "/machines/pve1")
	for _, attendu := range []string{`<html lang="en"`, "Delete the machine", "Machine details", "Edit the machine",
		"only sends the number of packages (39)", "Monitoring templates", ">Charts<"} {
		if !strings.Contains(en, attendu) {
			t.Errorf("anglais : %q absent", attendu)
		}
	}
	// Plus de français visible dans les titres et les boutons.
	for _, interdit := range []string{"Supprimer la machine", "Détails de la machine", "<strong>Modifier la machine</strong>",
		"Surveillance et modèles", "Enregistrer les choix", "paquets à mettre à jour"} {
		if strings.Contains(en, interdit) {
			t.Errorf("anglais : %q encore en français", interdit)
		}
	}
}
