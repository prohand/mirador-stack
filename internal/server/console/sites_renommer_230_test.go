// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// Revue du 16/12 (SPEC § 230) : renommer ou fusionner un site emporte
// aussi les périmètres des comptes, les exclusions des règles et les
// destinataires des notifications.
func TestSitesRenommerReferences(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/settings/sites")
	ctx := context.Background()
	poster := func(v url.Values) {
		v.Set("csrf", csrf)
		b.post(c, "/settings/sites", v)
	}
	for _, s := range []string{"maison", "bureau"} {
		poster(url.Values{"liste": {"sites"}, "action": {"ajouter"}, "valeur": {s}})
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := b.db.Exec(q, args...); err != nil {
			t.Fatalf("%s : %v", q, err)
		}
	}
	exec(`INSERT INTO machines(nom, statut, cree_le, site) VALUES ('pc1', 'approuvee', 1, 'maison')`)
	exec(`INSERT INTO utilisateurs(nom, role, mot_de_passe, cree_le, perimetre) VALUES ('lect', 'lecture', 'x', 1, 'site:bureau,maison')`)
	exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('alertes.sauf', '{"DisqueFaible":["site:maison","pc9"],"Ping":["site:maison","site:bureau"]}', 1)`)
	exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('notifications', ?, 1)`,
		`{"destinataires":[{"cible":"site:maison","canal":"ntfy","adresse":"alertes-maison"},{"cible":"site:bureau","canal":"ntfy","adresse":"alertes-maison"}]}`)

	_, corps, _ := b.get(c, "/settings/sites?liste=sites&renommer=maison")
	for _, attendu := range []string{"1 compte limité", "2 règles qui excluent", "1 destinataire"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("impact : %q absent", attendu)
		}
	}

	// Renommer maison → domicile.
	poster(url.Values{"liste": {"sites"}, "action": {"renommer"}, "valeur": {"maison"}, "nouveau": {"domicile"}})
	var perim string
	_ = b.db.QueryRow(`SELECT perimetre FROM utilisateurs WHERE nom = 'lect'`).Scan(&perim)
	if perim != "site:bureau,domicile" {
		t.Errorf("périmètre : %q", perim)
	}
	sauf, err := alertes.LireSauf(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(sauf["DisqueFaible"], ",") != "site:domicile,pc9" || strings.Join(sauf["Ping"], ",") != "site:domicile,site:bureau" {
		t.Errorf("exclusions : %v", sauf)
	}
	r, err := notif.LireReglages(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Destinataires) != 2 || r.Destinataires[0].Cible != "site:domicile" {
		t.Errorf("destinataires : %+v", r.Destinataires)
	}

	// Fusion domicile → bureau : doublons retirés partout.
	poster(url.Values{"liste": {"sites"}, "action": {"renommer"}, "valeur": {"domicile"}, "nouveau": {"bureau"}, "fusionner": {"1"}})
	_ = b.db.QueryRow(`SELECT perimetre FROM utilisateurs WHERE nom = 'lect'`).Scan(&perim)
	if perim != "site:bureau" {
		t.Errorf("périmètre après fusion : %q", perim)
	}
	sauf, _ = alertes.LireSauf(ctx, b.db)
	if strings.Join(sauf["Ping"], ",") != "site:bureau" {
		t.Errorf("exclusions après fusion : %v", sauf)
	}
	r, _ = notif.LireReglages(ctx, b.db)
	if len(r.Destinataires) != 1 || r.Destinataires[0].Cible != "site:bureau" {
		t.Errorf("destinataires après fusion : %+v", r.Destinataires)
	}
}
