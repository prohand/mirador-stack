// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/portsinternet"
)

// sudo sans mot de passe, fin de support, redémarrage, HTTPS trop ancien
// (SPEC § 368 à 370).
func TestCyberExpose(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, app := b.h.maintenant(), db.Appender(t.Context())
	serie := func(v float64, de, a int, etq ...string) { // minutes avant maintenant
		for i := de; i >= a; i-- {
			if _, err := app.Append(0, labels.FromStrings(etq...), m.Add(-time.Duration(i)*time.Minute).UnixMilli(), v); err != nil {
				t.Fatal(err)
			}
		}
	}
	const sudo = "mirador_sudo_sans_mot_de_passe"
	for _, x := range []string{"web1", "web2"} {
		serie(1, 50, 0, "__name__", "mirador_taches_systeme_lues", "instance", x)
		serie(1, 50, 0, "__name__", sudo, "instance", x, "compte", "debian", "tout", "true", "commandes", "0")
	}
	serie(1, 50, 20, "__name__", sudo, "instance", "web1", "compte", "parti", "tout", "true", "commandes", "0")
	serie(1, 50, 0, "__name__", sudo, "instance", "web1", "compte", "copie", "tout", "false", "commandes", "2")
	serie(1, 5, 0, "__name__", "node_reboot_required", "instance", "web2")
	serie(0, 5, 0, "__name__", "node_reboot_required", "instance", "web1")
	serie(1, 5, 0, "__name__", "node_os_info", "instance", "web1", "id", "debian", "version_id", "9", "pretty_name", "Debian 9")
	serie(1, 5, 0, "__name__", "mirador_sonde_tls_ancien", "instance", "mirador-server", "sonde", "Vieux site", "cible", "https://vieux.example.org/?cle=SECRET")
	serie(0, 5, 0, "__name__", "mirador_sonde_tls_ancien", "instance", "mirador-server", "sonde", "Bon site", "cible", "https://bon.example.org/")
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	points := func() string {
		var out []string
		for _, g := range b.c.lirePointsCyber(t.Context(), m).Groupes {
			for _, l := range g.Lignes {
				if g.Titre != "Protections pas activées" {
					out = append(out, strings.TrimSpace(fmt.Sprintf("%s: %s %s %s", g.Titre, l.Machine, l.Objet, l.Texte)))
				}
			}
		}
		return strings.Join(out, "\n")
	}
	const voulu = `sudo sans mot de passe: web1 debian
sudo sans mot de passe: web2 debian
Systèmes qui ne reçoivent plus de corrections: web1  Debian 9 · 2022-07-01
Machines à redémarrer: web2
Sites qui acceptent un HTTPS trop ancien:  Vieux site vieux.example.org
sudo sans mot de passe, pour quelques commandes seulement: web1 copie`
	if got := points(); got != voulu {
		t.Errorf("points :\n%s", got)
	}
	_, corps, _ := b.get(c, "/cybersecurity")
	pageContient(t, corps, []string{"toutes les commandes", `value="sudo*|debian"`, "commandes permises <code>2</code>", `href="/probes/Vieux%20site"`}, []string{"SECRET", "parti"})
	b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {"sudo*|debian"}, "texte": {"sudo sans mot de passe"}})
	if got := points(); strings.Contains(got, "debian") {
		t.Errorf("« C'est voulu partout » sans effet :\n%s", got)
	}
}

// Onglet « Vu d'Internet » (SPEC § 367).
func TestCyberInternet(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	if _, err := b.c.db.Exec(`UPDATE machines SET derniere_ip = '203.0.113.7' WHERE nom = 'web1'`); err != nil {
		t.Fatal(err)
	}
	ouverts := map[string]bool{"203.0.113.7:22": true, "203.0.113.7:3306": true, "203.0.113.7:8006": true}
	b.c.opt.PortsInternet = &portsinternet.Suivi{DB: b.c.db, Journal: b.c.journal, Connecter: func(_ context.Context, cible string) error {
		if ouverts[cible] {
			return nil
		}
		return context.DeadlineExceeded
	}}
	avant := resoudreHote
	resoudreHote = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.51.100.1")}, nil
	}
	t.Cleanup(func() { resoudreHote = avant })
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func() string { _, x, _ := b.get(c, cheminInternet); return x }
	poster := func(v url.Values) string { // la page qui suit, avec son message
		t.Helper()
		v.Set("csrf", b.csrf(c, cheminInternet))
		b.post(c, "/cybersecurity", v)
		return page()
	}
	if _, err := b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, '{"ingestion":"https://envoi.example.org"}', 0, 'test')`, "interface"); err != nil {
		t.Fatal(err)
	}
	pageContient(t, page(), []string{`name="proposee" value="203.0.113.7"`, "web1"}, []string{"Tester maintenant"})
	for _, x := range [][2]string{{"192.168.1.1", "dresse publique seulement"}, {"exemple", "as une adresse IP"}, {"198.51.100.1", "serveur mirador lui-même"}} {
		pageContient(t, poster(url.Values{"action": {"internet"}, "adresses": {x[0]}}), []string{x[1]}, []string{"Tester maintenant"})
	}
	poster(url.Values{"action": {"internet"}, "proposee": {"203.0.113.7"}})
	pageContient(t, page(), []string{"premier test en attente", "Tester maintenant"}, []string{`name="proposee"`})
	if err := b.c.opt.PortsInternet.Tour(t.Context(), b.h.maintenant(), false); err != nil {
		t.Fatal(err)
	}
	pageContient(t, page(), []string{"<code>tcp/3306</code>", "MySQL / MariaDB", "à fermer", "Proxmox VE", "à protéger", "<code>tcp/22</code>"}, []string{"nouveau</span>"})
	_, corps, _ := b.get(c, "/cybersecurity")
	pageContient(t, corps, []string{"Services dangereux joignables depuis Internet", "MySQL / MariaDB <code>tcp/3306</code>", "Pages d'administration joignables depuis Internet"}, []string{"SSH <code>tcp/22"})
	poster(url.Values{"action": {"accepter"}, "cle": {cleInternet("203.0.113.7", 8006)}, "texte": {"x"}})
	pageContient(t, page(), []string{"voulu</span>"}, []string{"à protéger"})
	pageContient(t, poster(url.Values{"action": {"internet"}, "adresses": {""}}), []string{"lus aucune adresse testée"}, []string{"tcp/3306"})
}
