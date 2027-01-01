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
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/portsinternet"
	essais "mirador-stack/internal/sondes"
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
	const connexion = "mirador_compte_admin_connexion_timestamp_seconds"
	// Il y a un mois : ces comptes existaient déjà (d'abord : la base écrit dans l'ordre).
	for _, x := range [][2]string{{"web1", "jamais"}, {"web1", "parssh"}, {"web2", "sanstrace"}, {"web2", "deploy"}} {
		serie(0, 30*24*60+5, 30*24*60+5, "__name__", connexion, "instance", x[0], "compte", x[1])
	}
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
	serie(1, 5, 0, "__name__", "mirador_sonde_hsts", "instance", "mirador-server", "sonde", "Bon site", "cible", "https://bon.example.org/")
	serie(0, 5, 0, "__name__", "mirador_sonde_hsts", "instance", "mirador-server", "sonde", "Par IP", "cible", "https://192.0.2.10:8006/")
	serie(0, 5, 0, "__name__", "mirador_sonde_hsts", "instance", "mirador-server", "sonde", "Vieux site", "cible", "https://vieux.example.org/?cle=SECRET")
	// Autorités P-256 (SPEC § 607) : certificat encore valable le 15/03/2027, puis fini avant.
	fins := "mirador_sonde_certificat_fin_timestamp_seconds"
	refus := float64(essais.RefusP256.Unix())
	for _, x := range []struct {
		nom, cible string
		fin        float64
		p256       bool
	}{{"Vieux site", "https://vieux.example.org/?cle=SECRET", refus + 1, true}, {"Par IP", "https://192.0.2.10:8006/", refus, true}, {"Bon site", "https://bon.example.org/", refus + 1, false}} {
		serie(x.fin, 5, 0, "__name__", fins, "instance", "mirador-server", "sonde", x.nom, "cible", x.cible)
		if x.p256 {
			serie(1, 5, 0, "__name__", "mirador_sonde_autorite_p256", "instance", "mirador-server", "sonde", x.nom, "cible", x.cible)
		}
	}
	// Comptes oubliés : 0 jamais, -1 système sans lastlog (SPEC § 371).
	for _, x := range []struct {
		m, compte string
		v         float64
	}{{"web1", "ancien", float64(m.AddDate(0, 0, -200).Unix())}, {"web1", "recent", float64(m.AddDate(0, 0, -10).Unix())}, {"web1", "jamais", 0},
		{"web1", "parssh", 0}, {"web2", "sanstrace", -1}, {"web2", "deploy", -1}, {"web1", "neuf", -1}, {"web1", "cree", 0}} {
		serie(x.v, 5, 0, "__name__", connexion, "instance", x.m, "compte", x.compte)
	}
	for _, x := range [][3]any{{"web1", "parssh", 20261105}, {"web2", "deploy", 20260915}} {
		if _, err := b.c.db.Exec(`INSERT INTO ssh_habitudes(machine, compte, jour, heures) VALUES (?, ?, ?, 1)`, x[0], x[1], x[2]); err != nil {
			t.Fatal(err)
		}
	}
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
Sites que Chrome refusera dès le 15 mars 2027:  Vieux site vieux.example.org
Aucune sauvegarde connue:   machines sans sauvegarde visible
sudo sans mot de passe, pour quelques commandes seulement: web1 copie
Autorité P-256 : certificats à renouveler avant le 15 mars 2027:  Par IP 192.0.2.10:8006
Comptes administrateurs pas utilisés depuis trois mois: web1 ancien
Comptes administrateurs pas utilisés depuis trois mois: web1 jamais
Comptes administrateurs pas utilisés depuis trois mois: web2 sanstrace
Sites qui n'imposent pas le HTTPS (HSTS):  Vieux site vieux.example.org`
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
	for _, x := range [][2]string{{"192.168.1.1", "dresse publique seulement"}, {"exemple", "as une adresse IP"}, {"198.51.100.1", "serveur Mirador lui-même"}} {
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

// Listes noires et faux mails (SPEC § 372 et 373).
func TestCyberMails(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	if _, err := b.c.db.Exec(`UPDATE machines SET derniere_ip = '203.0.113.7' WHERE nom = 'web1'`); err != nil {
		t.Fatal(err)
	}
	b.c.opt.PortsInternet = &portsinternet.Suivi{DB: b.c.db, Journal: b.c.journal}
	dns := &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal, Adresses: func(ctx context.Context) ([]string, error) { return portsinternet.Lire(ctx, b.c.db) },
		Messagerie: func(context.Context) map[string]dnspublic.Cle {
			return map[string]dnspublic.Cle{"mail.example.org": {Selecteur: "dkim", Publique: "MIIB"}}
		}}
	b.c.opt.DNSPublic = dns
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { t.Helper(); _, x, _ := b.get(c, u); return x }
	poster := func(v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(c, cheminInternet))
		b.post(c, "/cybersecurity", v)
	}
	domaines := func(x string) string {
		t.Helper()
		b.post(c, cheminDomaines, url.Values{"csrf": {b.csrf(c, cheminDomaines)}, "domaines": {x}})
		return page(cheminDomaines)
	}
	pageContient(t, page(cheminDomaines), []string{"mail.example.org", "vérification en attente", "vérifiés d'office"}, nil)
	pageContient(t, domaines("nas.lan"), []string{"nas.lan"}, []string{"domaines enregistrés"})
	pageContient(t, domaines("example.com @example.net"), []string{"omaines enregistrés", "<b>example.com</b>", "<b>example.net</b>"}, nil)
	poster(url.Values{"action": {"internet"}, "adresses": {"203.0.113.7"}})
	const r = `{"le":1762000000,"adresses":{"203.0.113.7":{"listes":[{"nom":"Spamhaus","sens":"envoi de spam"}]}},"muettes":["PSBL"],"domaines":{
		"example.com":{"spf":{"etat":"erreur","texte":"autorise tout Internet"},"dkim":{"texte":"aucune clé"},"dmarc":{"etat":"ok","texte":"x"}},
		"example.net":{"spf":{"etat":"ok","texte":"x"},"dkim":{"etat":"ok","texte":"x"},"dmarc":{"etat":"attention","texte":"absent"}},
		"mail.example.org":{"spf":{"etat":"ok","texte":"x"},"dkim":{"etat":"ok","texte":"x"},"dmarc":{"etat":"ok","texte":"x"}}}}`
	if _, err := b.c.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.resultats', ?, 0, 'test')`, r); err != nil {
		t.Fatal(err)
	}
	pageContient(t, page(cheminInternet), []string{"https://check.spamhaus.org/", "envoi de spam", "PSBL", `href="/domains"`}, []string{"autorise tout Internet"})
	pageContient(t, page(cheminDomaines), []string{"autorise tout Internet", "en place"}, nil)
	x := page("/cybersecurity")
	pageContient(t, x, []string{"Mails : protection d'un domaine cassée", "Domaines faciles à imiter par mail", "Vos adresses sur une liste noire", `value="listee|203.0.113.7|Spamhaus"`}, []string{"mail.example.org"})
	poster(url.Values{"action": {"accepter"}, "cle": {"listee|203.0.113.7|Spamhaus"}, "texte": {"x"}})
	pageContient(t, page("/cybersecurity"), nil, []string{"Vos adresses sur une liste noire</b></summary>"})
}

func TestCouvert(t *testing.T) {
	a := map[string]bool{"mail|example.org|SPF,DMARC": true, "mail!|example.net|SPF,DKIM": true, "listee|203.0.113.7|SpamCop, Spamhaus": true, "sudo|web1|bob": true}
	for cle, voulu := range map[string]bool{
		"": false, "sudo|web1|bob": true, "sudo|web1|bo": false,
		"mail|example.org|SPF,DMARC": true, "mail|example.org|DMARC": true, "mail|example.org|SPF,DKIM,DMARC": false, "mail|example.com|DMARC": false,
		"mail!|example.org|DMARC":     false, // devenu grave : à revoir
		"mail|example.net|DKIM":       true,
		"listee|203.0.113.7|Spamhaus": true, "listee|203.0.113.7|PSBL, Spamhaus": false,
	} {
		if couvert(a, cle) != voulu {
			t.Errorf("%q : %v", cle, !voulu)
		}
	}
}
