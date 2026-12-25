// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/changements"
)

// Page Cybersécurité (SPEC § 348) : failles exploitées, changements, points
// acceptés puis remis ; réservée aux administrateurs.
func TestPageCyber(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := b.c.db.Exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO cve_exploitees(cve, ajoutee, rancon) VALUES ('CVE-2026-0001', '2026-12-01', 1), ('CVE-2026-0002', '2026-12-02', 0)`)
	exec(`INSERT INTO cve_a_corriger(machine, cve, paquet) VALUES ('web1', 'CVE-2026-0001', 'openssl'), ('web1', 'CVE-2026-0002', 'openssl')`)
	exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, ?, 'alice ajouté au groupe sudo')`, m.Add(-time.Hour).Unix(), changements.Droits)
	_, corps, _ := b.get(c, "/cybersecurity")
	for _, x := range []string{"openssl : CVE-2026-0001, CVE-2026-0002", "rançongiciel", "alice ajouté au groupe sudo", "Protections pas activées", `value="module|cve"`, `href="/address"`} {
		if x == `href="/address"` {
			x = `action="/address"`
		}
		if !strings.Contains(corps, x) {
			t.Errorf("%q absent", x)
		}
	}
	post := func(action, cle string) {
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {action}, "cle": {cle}, "texte": {"Protections pas activées"}})
	}
	post("accepter", "module|cve")
	post("accepter", "module|cve") // deux fois : une ligne
	_, corps, _ = b.get(c, "/cybersecurity")
	if !strings.Contains(corps, "1 point accepté") || !strings.Contains(corps, `value="remettre"`) || strings.Contains(corps, "Failles corrigées par les mises à jour") {
		t.Error("point accepté toujours montré")
	}
	post("remettre", "module|cve")
	if _, corps, _ = b.get(c, "/cybersecurity"); strings.Contains(corps, "point accepté") || !strings.Contains(corps, "Failles corrigées par les mises à jour") {
		t.Error("point pas remis")
	}
	var n int
	_ = b.c.db.QueryRow(`SELECT count(*) FROM audit WHERE action LIKE 'cyber_%'`).Scan(&n)
	if n != 3 {
		t.Errorf("audit : %d", n)
	}
	post("accepter", strings.Repeat("x", 300))
	if l := b.c.lireCyberAcceptes(t.Context()); len(l) != 0 {
		t.Errorf("clé trop longue gardée : %+v", l)
	}
}

// Page d'une adresse (SPEC § 349).
func TestPageAdresse(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	if _, err := b.c.db.Exec(`INSERT INTO ssh_adresses(machine, adresse, utilisateur, premiere, derniere) VALUES ('web1', '203.0.113.7', 'admin · publickey', ?, ?)`,
		m.Unix(), m.Unix()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, "/address?ip=203.0.113.7")
	for _, x := range []string{"Connexions SSH réussies", "admin · publickey", "activer la liste de blocage", `href="/logs?periode=24h&amp;q=%22203.0.113.7%22"`} {
		if !strings.Contains(corps, x) {
			t.Errorf("%q absent", x)
		}
	}
	for _, x := range []struct{ ip, attendu string }{{"", "Écrire une adresse"}, {"<b>x", "adresse IP entière attendue"}, {"198.51.100.9", "Rien d'autre sur cette adresse"}} {
		code, corps, _ := b.get(c, "/address?ip="+url.QueryEscape(x.ip))
		if code != http.StatusOK || !strings.Contains(corps, x.attendu) || strings.Contains(corps, "<b>x") {
			t.Errorf("%q : %d, %q absent", x.ip, code, x.attendu)
		}
	}
	// Bloquer depuis la page : retour sur la page, jamais ailleurs.
	b.post(c, "/blocked-flows/block", url.Values{"csrf": {b.csrf(c, "/address")}, "action": {"reglages"}, "min_pare_feux": {"2"}, "min_blocages": {"100"}, "jours": {"7"}})
	r := blocageDefaut()
	r.Actif = true
	if err := b.c.ecrireBlocage(t.Context(), r, "admin", "essai", "", m); err != nil {
		t.Fatal(err)
	}
	b.post(c, "/blocked-flows/block", url.Values{"csrf": {b.csrf(c, "/address")}, "action": {"confirmer"}, "ip": {"198.51.100.9"}, "duree": {"7"}, "retour": {"/address?ip=198.51.100.9"}})
	if _, corps, _ := b.get(c, "/address?ip=198.51.100.9"); !strings.Contains(corps, `>bloquée</span>`) || !strings.Contains(corps, `name="retour" value="/address?ip=198.51.100.9"`) {
		t.Error("adresse pas bloquée depuis sa page")
	}
}
