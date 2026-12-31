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
