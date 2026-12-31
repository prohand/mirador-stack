// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "testing"

// Raison d'une mise à jour en échec, écrite par l'agent en français : traduite
// dans la page Mises à jour aussi, pour la machine d'essai comme dans la liste
// (SPEC § 582).
func TestEchecMajTraduit(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.executer(t, `INSERT INTO versions_binaires(produit, version, architecture, sha256, taille, signature, publiee_le)
		VALUES ('mirador-agent', '0.7.0', 'amd64', 'x', 1, 'x', 1)`)
	b.executer(t, `INSERT INTO machines(nom, statut, version_agent, version_cible, maj_echec, cree_le, vu_le, battement_le)
		VALUES ('pve1', 'approuvee', '0.6.0', '0.7.0', '0.7.0 : serveur injoignable après la mise à jour', 0, 0, 1)`)
	const fr, en = "0.7.0 : serveur injoignable après la mise à jour", "0.7.0: server unreachable after the update"
	const essai = `</span> `
	_, corps, _ := b.get(c, "/updates")
	pageContient(t, corps, []string{essai + fr, `<div class="maj-err">` + fr}, nil)
	_, anglais := b.getAvec(c, "/updates", "Cookie", "mirador_langue=en")
	pageContient(t, string(anglais), []string{essai + en, `<div class="maj-err">` + en}, []string{fr})
}

// Même chose pour un relevé des paquets en échec : Mises à jour système et
// fiche de la machine.
func TestEchecPaquetsTraduit(t *testing.T) {
	b := nouveauBanc(t)
	raisons := map[string][2]string{
		"web1": {"apt-get : code de sortie 100", "apt-get: exit code 100"},
		"web2": {"apt-get : pas de réponse en 2 min", "apt-get: no answer in 2 min"},
		"web3": {"apt-get arrêté (signal: killed)", "apt-get stopped (signal: killed)"},
	}
	var series []serieTest
	for nom, r := range raisons {
		b.machinesApprouvees(t, nom)
		series = append(series, serieTest{[]string{"__name__", "apt_upgrades_pending", "instance", nom}, constante(4)},
			serieTest{[]string{"__name__", "apt_upgrades_calcule_le", "instance", nom}, constante(1)},
			serieTest{[]string{"__name__", "mirador_agent_mises_a_jour_echec", "instance", nom, "raison", r[0]}, constante(1)})
	}
	b.metriquesSimulees(t, series)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, francais, _ := b.get(c, "/system-updates")
	_, anglais := b.getAvec(c, "/system-updates", "Cookie", "mirador_langue=en")
	for nom, r := range raisons {
		pageContient(t, francais, []string{"« " + r[0] + " »"}, nil)
		pageContient(t, string(anglais), []string{r[1]}, []string{r[0]})
		_, fiche := b.getAvec(c, "/machines/"+nom, "Cookie", "mirador_langue=en")
		pageContient(t, blocDetails(string(fiche), `id="paquets"`), []string{r[1]}, []string{r[0]})
	}
}
