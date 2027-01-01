// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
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
	_, chg, _ := b.get(c, "/cybersecurity?vue=changements")
	corps += chg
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
	// Depuis la page Cybersécurité (SPEC § 350) : retour sur son tableau.
	_, _, h := b.post(c, "/blocked-flows/block", url.Values{"csrf": {b.csrf(c, "/address")}, "action": {"confirmer"}, "ip": {"198.51.100.10"}, "duree": {"auto"}, "retour": {"/cybersecurity?vue=adresses"}})
	if l := h.Get("Location"); l != "/cybersecurity?vue=adresses" {
		t.Errorf("retour : %q", l)
	}
	if _, corps, _ := b.get(c, "/address?ip=198.51.100.10"); !strings.Contains(corps, `>bloquée</span>`) {
		t.Error("adresse pas bloquée depuis la page Cybersécurité")
	}
}

// Connexions ratées à mirador (SPEC § 350) : comptées par adresse, jamais le
// nom tapé ; 7 jours et maxEchecsJour adresses par jour.
func TestEchecsConsole(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	b.c.echecs.attente = nil // essais faux de premierAdmin
	for range 3 {
		b.c.noterEchec("203.0.113.8", "(invalide)", "essai")
	}
	b.c.noterEchec("::ffff:203.0.113.8", "x", "essai") // même adresse
	b.c.noterEchec("invalid IP", "x", "essai")
	l, n, err := b.c.refusConsole(t.Context(), debutAttaques(true, m), m, "")
	if err != nil || n != 4 || len(l) != 1 || l[0].Nom != "203.0.113.8" || l[0].N != 4 {
		t.Fatalf("%+v, %d, %v", l, n, err)
	}
	for _, u := range []string{"/cybersecurity?vue=connexions", "/address?ip=203.0.113.8"} {
		if _, corps, _ := b.get(c, u); !strings.Contains(corps, "Connexions ratées à Mirador") || !strings.Contains(corps, "203.0.113.8") {
			t.Errorf("%s : connexions ratées absentes", u)
		}
	}
	// Rafale depuis beaucoup d'adresses : mémoire et base bornées.
	for i := range 3 * maxEchecsAttente {
		b.c.noterEchec(fmt.Sprintf("2001:db8::%x", i+1), "x", "essai")
	}
	if k := len(b.c.echecs.attente); k != maxEchecsAttente {
		t.Errorf("en attente : %d", k)
	}
	b.c.ecrireEchecs(t.Context(), m)
	var lignes int
	_ = b.c.db.QueryRow(`SELECT count(*) FROM console_echecs`).Scan(&lignes)
	if lignes != maxEchecsJour {
		t.Errorf("lignes : %d", lignes)
	}
	if l, _, _ := b.c.refusConsole(t.Context(), debutAttaques(true, m), m, "203.0.113.8"); len(l) != 1 || l[0].N != 4 {
		t.Errorf("la plus insistante a été perdue : %+v", l)
	}
	b.c.noterEchec("203.0.113.8", "x", "essai")
	b.c.ecrireEchecs(t.Context(), m.AddDate(0, 0, 9))
	if _ = b.c.db.QueryRow(`SELECT count(*) FROM console_echecs`).Scan(&lignes); lignes != 1 {
		t.Errorf("7 jours : %d lignes", lignes)
	}
}

// Suite de la page (SPEC § 350 et 351) : tableau, connexions, ports,
// conteneurs, compteur du menu.
func TestPageCyberSuite(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := b.h.maintenant()
	app := db.Appender(t.Context())
	serie := func(v float64, etq ...string) {
		for i := 20; i >= 0; i-- {
			if _, err := app.Append(0, labels.FromStrings(etq...), m.Add(-time.Duration(i)*30*time.Second).UnixMilli(), v); err != nil {
				t.Fatal(err)
			}
		}
	}
	const risque = "node_docker_container_risk"
	serie(1, "__name__", risque, "instance", "web1", "name", "base", "risk", "port", "detail", "5433:5432/tcp, 8080:80/tcp")
	serie(1, "__name__", risque, "instance", "web1", "name", "outil", "risk", "socket")
	serie(1, "__name__", risque, "instance", "web1", "name", "outil", "risk", "futur")
	serie(1, "__name__", "mirador_sshd_info", "instance", "web1", "root", "yes", "mot_de_passe", "oui", "mot_de_passe_vide", "non")
	serie(0, "__name__", "node_firewall_input_policy_drop", "instance", "web2")
	serie(1, "__name__", "node_firewall_input_policy_drop", "instance", "inconnue")
	serie(3, "__name__", "apt_upgrades_security_pending", "instance", "web2")
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, x := range []string{"Port ouvert : tcp/8443", "Port fermé : tcp/21"} {
		if _, err := b.c.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, 'port', ?)`, m.Unix(), x); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.c.db.Exec(`INSERT INTO ssh_adresses(machine, adresse, utilisateur, premiere, derniere, nouvelle_jusqua) VALUES ('web1', '203.0.113.7', 'admin · publickey', ?1, ?1, ?1 + 60)`, m.Unix()); err != nil {
		t.Fatal(err)
	}
	var corps string
	for _, o := range ongletsCyber {
		_, x, _ := b.get(c, "/cybersecurity?vue="+o.Cle)
		// La pastille « À traiter » reste la même dans tous les onglets : les
		// graves, comme dans le menu (le mot est écrit, SPEC § 593), et le total dans l'infobulle (SPEC § 536).
		if !strings.Contains(x, `title="1 grave / 4 points">1 grave</span>`) || strings.Count(x, `class="actif" aria-current="page">`+o.Nom) != 1 {
			t.Errorf("onglet %q : pastille ou onglet ouvert", o.Nom)
		}
		corps += x
	}
	if _, x, _ := b.get(c, "/cybersecurity?vue=inconnue"); !strings.Contains(x, `id="points"`) {
		t.Error("onglet inconnu : premier onglet attendu")
	}
	for _, x := range []string{"PostgreSQL · tcp/5433", "accès au socket Docker", "base (8080)", "root par mot de passe", "ouvert par défaut", "nouvelle adresse", "tcp/8443", "admin · publickey"} {
		if !strings.Contains(corps, x) {
			t.Errorf("%q absent", x)
		}
	}
	for _, x := range []string{"tcp/21", "inconnue", "futur"} {
		if strings.Contains(corps, x) {
			t.Errorf("%q ne devrait pas être là", x)
		}
	}
	// Compteur : root par mot de passe ; accepté, il disparaît tout de suite.
	if _, corps, _ := b.get(c, "/fragments/menu"); !strings.Contains(corps, `"cyber":{"n":1`) {
		t.Error("compteur du menu absent : " + corps)
	}
	b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {"ssh-root|web1"}, "texte": {"SSH"}})
	if _, corps, _ := b.get(c, "/fragments/menu"); !strings.Contains(corps, `"cyber":{"n":0`) {
		t.Error("compteur pas remis à jour : " + corps)
	}
	// Chaque « C'est voulu » de la page, avec la clé que la page envoie : la
	// ligne disparaît (SPEC § 363 : une espace en fin de clé l'en empêchait).
	cles := func() (l []string) {
		_, corps, _ := b.get(c, "/cybersecurity")
		for _, x := range regexp.MustCompile(`name="cle" value="([^"]*)"><input type="hidden" name="texte"`).FindAllStringSubmatch(corps, -1) {
			l = append(l, html.UnescapeString(x[1]))
		}
		return l
	}
	avant := cles()
	if !slices.ContainsFunc(avant, func(k string) bool { return strings.HasPrefix(k, "ct|") }) {
		t.Fatalf("aucun conteneur dans %q", avant)
	}
	for _, k := range avant {
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {k}, "texte": {"essai"}})
	}
	if reste := cles(); len(reste) != 0 {
		t.Errorf("« C'est voulu » sans effet : %q", reste)
	}
	if s := b.c.ligneResumeSecurite(t.Context(), m.Add(-7*unJour), m, i18n.FR); s != "" {
		t.Errorf("rien à dire, et pourtant : %q", s)
	}
	for range 10 {
		b.c.noterEchec("203.0.113.8", "x", "essai")
	}
	if s := b.c.ligneResumeSecurite(t.Context(), m.Add(-7*unJour), m, i18n.FR); s != "🛡️ Cybersécurité : 12 connexions ratées à Mirador" {
		t.Errorf("résumé : %q", s)
	}
}
