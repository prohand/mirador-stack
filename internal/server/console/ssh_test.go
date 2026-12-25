// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// « C'est moi » sur l'alerte SshAdresseNouvelle (demande du 27/11) :
// l'adresse vient de l'alerte, elle devient connue, l'action est auditée.
func TestSSHCestMoi(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	inserer := func(regle, etq string) string {
		res, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, 'warning', 'active', ?, ?)`,
			regle, etq, m.UnixMilli(), m.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return "/alerts/" + strconv.FormatInt(id, 10)
	}
	page := inserer("SshAdresseNouvelle", `{"alertname":"SshAdresseNouvelle","instance":"web1","adresse":"198.51.100.23","utilisateur":"admin · publickey"}`)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(c, page); !strings.Contains(corps, `value="ssh_connue"`) || !strings.Contains(corps, "<code>198.51.100.23</code>") {
		t.Fatal("bouton « C'est moi » absent")
	}
	if _, corps, _ := b.get(c, page); !strings.Contains(corps, `name="portee" value="machine"`) || !strings.Contains(corps, "Seulement sur web1") {
		t.Error("bouton « Seulement sur web1 » absent")
	}
	b.post(c, page, url.Values{"csrf": {b.csrf(c, page)}, "action": {"ssh_connue"}, "portee": {"machine"}, "adresse": {"203.0.113.66"}})
	var adr, machine string
	_ = b.c.db.QueryRow(`SELECT prefixe, machine FROM ssh_connues`).Scan(&adr, &machine)
	if adr != "198.51.100.23/32" || machine != "web1" {
		t.Fatalf("adresse connue : %q %q (celle du formulaire ne doit pas compter)", adr, machine)
	}
	var n int
	_ = b.c.db.QueryRow(`SELECT count(*) FROM audit WHERE action = 'ssh_adresse_connue'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit : %d", n)
	}
	// Même bouton sur « réussie après beaucoup d'échecs » (SPEC § 343).
	apres := inserer("SshReussiApresEchecs", `{"alertname":"SshReussiApresEchecs","instance":"web2","adresse":"198.51.100.24","utilisateur":"admin · password"}`)
	b.post(c, apres, url.Values{"csrf": {b.csrf(c, apres)}, "action": {"ssh_connue"}, "portee": {"toutes"}})
	_ = b.c.db.QueryRow(`SELECT count(*) FROM ssh_connues WHERE prefixe = '198.51.100.24/32' AND machine = ''`).Scan(&n)
	if n != 1 {
		t.Error("« C'est moi » sans effet sur SshReussiApresEchecs")
	}
	_, _ = b.c.db.Exec(`DELETE FROM ssh_connues WHERE prefixe = '198.51.100.24/32'`)
	// Autre alerte : pas de bouton, action refusée.
	autre := inserer("CpuEleve", `{"alertname":"CpuEleve","instance":"web1","adresse":"192.0.2.1"}`)
	if _, corps, _ := b.get(c, autre); strings.Contains(corps, `value="ssh_connue"`) {
		t.Error("bouton sur une autre alerte")
	}
	b.post(c, autre, url.Values{"csrf": {b.csrf(c, autre)}, "action": {"ssh_connue"}})
	_ = b.c.db.QueryRow(`SELECT count(*) FROM ssh_connues`).Scan(&n)
	if n != 1 {
		t.Errorf("adresse d'une autre alerte rendue connue : %d", n)
	}
}

// Réglages › Sécurité : adresses SSH connues, ajout (toutes ou une machine)
// et retrait (retour du 27/11).
func TestSSHConnuesSecurite(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ajouter := func(plage, machine string) {
		b.post(c, "/security/ssh", url.Values{"csrf": {b.csrf(c, "/security")}, "action": {"ajouter"}, "plage": {plage}, "machine": {machine}, "note": {"box"},
			"code": {b.code(secret)}})
	}
	// Code 2FA ressaisi même en mode administration (revue du 28/11).
	b.post(c, "/security/ssh", url.Values{"csrf": {b.csrf(c, "/security")}, "action": {"ajouter"}, "plage": {"192.0.2.0/24"}})
	ajouter("203.0.113.0/24", "")
	ajouter("198.51.100.7", "web1")
	ajouter("0.0.0.0/0", "")         // trop large : refusé
	ajouter("192.0.2.1", "inconnue") // machine inconnue : refusé
	_, corps, _ := b.get(c, "/security")
	for _, attendu := range []string{"Adresses SSH connues (2)", "<code>203.0.113.0/24</code>", "<code>198.51.100.7/32</code>", `href="/machines/web1">web1</a>`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Sécurité : %q absent", attendu)
		}
	}
	var id string
	_ = b.c.db.QueryRow(`SELECT id FROM ssh_connues WHERE machine = 'web1'`).Scan(&id)
	b.post(c, "/security/ssh", url.Values{"csrf": {b.csrf(c, "/security")}, "action": {"retirer"}, "id": {id}})
	var n int
	_ = b.c.db.QueryRow(`SELECT count(*) FROM ssh_connues`).Scan(&n)
	if n != 1 {
		t.Errorf("après retrait : %d", n)
	}
	_ = b.c.db.QueryRow(`SELECT count(*) FROM audit WHERE action IN ('ssh_adresse_connue', 'ssh_adresse_retiree')`).Scan(&n)
	if n != 3 {
		t.Errorf("audit : %d", n)
	}

	// Plusieurs machines d'un coup (sélecteur commun, SPEC § 216) : cases
	// + champ « coller ».
	b.machinesApprouvees(t, "web2", "web3")
	b.post(c, "/security/ssh", url.Values{"csrf": {b.csrf(c, "/security")}, "action": {"ajouter"}, "plage": {"192.0.2.9"},
		"machine": {"web1"}, "machine_texte": {"web2, web3"}, "code": {b.code(secret)}})
	_ = b.c.db.QueryRow(`SELECT count(*) FROM ssh_connues WHERE prefixe = '192.0.2.9/32'`).Scan(&n)
	if n != 3 {
		t.Errorf("plusieurs machines : %d lignes", n)
	}
	// Modifier : formulaire prérempli, puis enregistré (une machine au plus).
	_ = b.c.db.QueryRow(`SELECT id FROM ssh_connues WHERE machine = 'web2'`).Scan(&id)
	_, corps, _ = b.get(c, "/security?modifier_ssh="+id)
	for _, attendu := range []string{"Modifier l'adresse connue n° " + id, `name="plage" required maxlength="50" value="192.0.2.9/32"`,
		`name="machine" value="web2" checked`, "data-un", `value="modifier"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("modification : %q absent\n%s", attendu, extrait(corps, "<summary>Modifier"))
		}
	}
	modif := url.Values{"csrf": {b.csrf(c, "/security")}, "action": {"modifier"}, "id": {id}, "plage": {"192.0.2.0/29"},
		"machine": {"web2", "web3"}, "note": {"vpn"}, "code": {b.code(secret)}}
	if _, _, h := b.post(c, "/security/ssh", modif); h.Get("Location") != "/security?modifier_ssh="+id {
		t.Errorf("deux machines : retour vers %q", h.Get("Location"))
	}
	modif.Del("machine")
	modif.Set("code", b.code(secret))
	b.post(c, "/security/ssh", modif)
	var pr, m, note string
	_ = b.c.db.QueryRow(`SELECT prefixe, machine, note FROM ssh_connues WHERE id = ?`, id).Scan(&pr, &m, &note)
	if pr != "192.0.2.0/29" || m != "" || note != "vpn" {
		t.Errorf("modifiée : %q %q %q", pr, m, note)
	}
	_ = b.c.db.QueryRow(`SELECT count(*) FROM audit WHERE action = 'ssh_adresse_modifiee'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit de la modification : %d", n)
	}
}
