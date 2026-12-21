// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/sauvegarde"
)

// Chiffres des onglets et détail des tuiles (SPEC § 263).
func TestTuilesSauv(t *testing.T) {
	d := vueSauvegardes{NbEchec: 1, NbAttention: 2, NbCopiesPb: 1, NbManuellesARefaire: 1,
		SansSauvegarde: []vmSansSauvegarde{{ID: "105"}}, MachinesSans: []machineSansSauv{{Nom: "a"}, {Nom: "b"}},
		Stockages: []stockageSauv{{PleinBientot: true}, {GroupesEnRetard: 2}, {}}}
	tuilesSauvL(&d, i18n.FR)
	o := d.Onglets
	if o.Sauvegardes.N != 3 || o.Sauvegardes.Classe != "erreur" || d.DetailRegarder != "1 en échec · 2 inhabituelles" {
		t.Errorf("sauvegardes : %+v / %q", o.Sauvegardes, d.DetailRegarder)
	}
	if o.Couverture.N != 4 || o.Couverture.Classe != "attention" || d.DetailSans != "1 VM · 2 machines" {
		t.Errorf("couverture : %+v / %q", o.Couverture, d.DetailSans)
	}
	if o.Copies.N != 1 || o.Stockage.N != 2 || o.Stockage.Classe != "erreur" {
		t.Errorf("copies, stockage : %+v %+v", o.Copies, o.Stockage)
	}
	var rien vueSauvegardes
	if tuilesSauvL(&rien, i18n.FR); rien.Onglets.Sauvegardes.N != 0 || rien.DetailRegarder != "" {
		t.Errorf("rien à signaler : %+v", rien.Onglets)
	}
}

// « Sauvegarder maintenant » sans cases (SPEC § 263) : même contenu que la
// sauvegarde planifiée ; les cases envoyées restent prises en compte.
func TestSauvegarderMaintenantContenu(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	r, _ := sauvegarde.LireReglages(ctx, b.db)
	r.Metriques = true
	if err := sauvegarde.EcrireReglages(ctx, b.db, r, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	csrf := b.csrf(c, "/settings/backups")
	dernier := func() (m, l bool) {
		_ = b.db.QueryRowContext(ctx, `SELECT metriques, logs FROM sauvegardes ORDER BY id DESC LIMIT 1`).Scan(&m, &l)
		return
	}
	b.post(c, "/settings/backups", url.Values{"csrf": {csrf}, "action": {"maintenant"}})
	if m, l := dernier(); !m || l {
		t.Errorf("sans cases : métriques %v, logs %v (attendu oui, non)", m, l)
	}
	b.post(c, "/settings/backups", url.Values{"csrf": {csrf}, "action": {"maintenant"}, "logs": {"1"}})
	if m, l := dernier(); m || !l {
		t.Errorf("cases envoyées : métriques %v, logs %v (attendu non, oui)", m, l)
	}
	_, page, _ := b.get(c, "/settings/backups")
	for _, attendu := range []string{`class="ligne-plan"`, `data-barre-enregistrer`, `data-barre-etat`} {
		if !strings.Contains(page, attendu) {
			t.Errorf("réglages : %q absent", attendu)
		}
	}
	if strings.Contains(page, "+ métriques") {
		t.Error("cases « + métriques » encore là")
	}
}
