// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/distant"
	"mirador-stack/internal/server/flotte"
)

// « Rétablir » et « Retirer » sur une machine dont la liste vient du groupe
// (revue du 02/01/2027) : retirer le dernier élément écrit une liste vide, que
// l'agent comprend ; avant, la liste du groupe revenait et rien ne changeait.
func TestRetablirUnChoixHeriteDuGroupe(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", "une longue phrase de passe")
	ctx := context.Background()
	if _, err := b.db.Exec(`INSERT INTO machines(id, nom, statut, cree_le, vu_le, groupe, capacites) VALUES
		(1, 'pve1', 'approuvee', 1, ?, 'proxmox', 'surveillance,elements,f'),
		(2, 'seule', 'approuvee', 1, ?, '', 'surveillance,elements,f')`, b.h.maintenant().Unix(), b.h.maintenant().Unix()); err != nil {
		t.Fatal(err)
	}
	csrf := b.csrf(c, "/settings/agents?portee=groupe:proxmox")
	b.post(c, "/settings/agents", url.Values{"csrf": {csrf}, "portee": {"groupe:proxmox"}, "systemd_ignorer": {"cron.service"},
		"fichiers_surveilles": {"/etc/nginx"}, "code": {b.code(secret)}})
	effectif := func(id int64) config.Agent {
		t.Helper()
		doc, _, err := flotte.ConfigMachine(ctx, b.db, id)
		if err != nil {
			t.Fatal(err)
		}
		d, err := distant.Decoder(strings.NewReader(string(doc)))
		if err != nil {
			t.Fatal(err)
		}
		// La machine a aussi une liste dans son fichier local.
		base := config.Defaut()
		base.Nom, base.Site, base.Env, base.URLMetriques, base.URLLogs = "pve1", "maison", "prod", "https://m.example.org/a", "https://m.example.org/b"
		base.SystemdIgnorer = []string{"local.service"}
		a, err := distant.Appliquer(base, d)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := effectif(1); len(a.SystemdIgnorer) != 1 || a.SystemdIgnorer[0] != "cron.service" || len(a.FichiersSurveilles) != 1 {
		t.Fatalf("réglage du groupe : %v, %v", a.SystemdIgnorer, a.FichiersSurveilles)
	}

	b.post(c, "/machines/pve1", url.Values{"csrf": {csrf}, "action": {"surveillance"}, "s.cron.service": {"retablir"},
		"fs./etc/nginx": {"retirer"}, "code": {b.code(secret)}})
	if a := effectif(1); len(a.SystemdIgnorer) != 0 || len(a.FichiersSurveilles) != 0 {
		t.Errorf("après Rétablir et Retirer : services ignorés %v, fichiers surveillés %v", a.SystemdIgnorer, a.FichiersSurveilles)
	}

	// La page de réglage montre la liste vide, la garde à l'enregistrement, et
	// l'héritage revient quand on vide le champ.
	page := "/settings/agents?portee=machine:1"
	_, html, _ := b.get(c, page)
	if !strings.Contains(html, `name="systemd_ignorer" value="rien"`) {
		t.Error("liste vide montrée comme une valeur héritée")
	}
	b.post(c, "/settings/agents", url.Values{"csrf": {csrf}, "portee": {"machine:1"}, "systemd_ignorer": {"rien"}, "code": {b.code(secret)}})
	if a := effectif(1); len(a.SystemdIgnorer) != 0 || len(a.FichiersSurveilles) != 1 {
		t.Errorf("après la page de réglage : %v, %v", a.SystemdIgnorer, a.FichiersSurveilles)
	}

	// Sans rien d'hérité, la clé part comme avant (réglage local rendu).
	b.post(c, "/machines/seule", url.Values{"csrf": {csrf}, "action": {"surveillance"}, "s.cron.service": {"ignorer"}, "code": {b.code(secret)}})
	b.post(c, "/machines/seule", url.Values{"csrf": {csrf}, "action": {"surveillance"}, "s.cron.service": {"retablir"}, "code": {b.code(secret)}})
	var doc string
	_ = b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'config_agent:machine:2'`).Scan(&doc)
	m := map[string]any{}
	_ = json.Unmarshal([]byte(doc), &m)
	if _, reste := m["systemd_ignorer"]; reste {
		t.Errorf("liste vide écrite sans raison : %s", doc)
	}
}
