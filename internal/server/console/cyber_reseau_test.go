// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/fluxbloques"
)

// Bloquer un réseau depuis la carte (SPEC § 516) : ses adresses vues et rien
// d'autre, après confirmation.
func TestBloquerReseau(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.geoEssai(t)
	m := b.blocagesEssai(t, "91.1.0.1")
	auj := b.h.maintenant()
	m.Recevoir("fw", protocole.FluxBloque{IP: netip.MustParseAddr("111.0.0.1"), Proto: "tcp", Port: 23, N: 5}, auj)
	m.Ecrire(t.Context(), true)
	ssh, err := fluxbloques.NouveauxEchecsSSH(t.Context(), b.db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	b.c.opt.Flux.SSH = ssh
	for i := range 103 {
		b.executer(t, `INSERT INTO ssh_echecs(jour, ip, machine, n) VALUES (?, ?, 'web1', ?)`, debutJour(auj), fmt.Sprintf("91.1.0.%d", i+1), 200-i)
	}
	b.executer(t, `INSERT INTO ssh_echecs(jour, ip, machine, n) VALUES (?, '91.9.0.5', 'web1', 3)`, debutJour(auj)) // autre réseau
	r := b.c.lireBlocage(t.Context())
	r.Exclus = "91.1.0.2"
	if err := b.c.ecrireBlocage(t.Context(), r, "test", "test", "", auj); err != nil {
		t.Fatal(err)
	}
	page := func(suite string) string {
		t.Helper()
		code, corps, _ := b.get(cl, "/cybersecurity?vue=adresses"+suite)
		if code != 200 {
			t.Fatal(suite, code)
		}
		return corps
	}
	nom := url.QueryEscape("Exemple <Cloud>")
	pageContient(t, page("&pays=DE"), []string{"reseau=Exemple&#43;%3CCloud%3E&amp;vue=adresses#bloquer"}, []string{`id="bloquer"`})
	corps := page("&pays=DE&reseau=" + nom)
	_, panneau, _ := strings.Cut(corps, `id="bloquer"`)
	panneau, _, _ = strings.Cut(panneau, "</form>")
	pageContient(t, corps, []string{"Protégées, jamais bloquées : 1.", "Pas montrées : 2."}, []string{"<Cloud>"})
	pageContient(t, panneau, []string{`value="91.1.0.1" checked`, `name="retour" value="/cybersecurity?pays=DE`}, []string{"91.1.0.2<", "91.9.0.5"})
	if n := strings.Count(panneau, "checkbox"); n != maxAdressesReseau {
		t.Errorf("%d adresses", n)
	}
	for _, x := range []string{"&reseau=" + nom, "&pays=DE&reseau=Autre", "&pays=DE&reseau=" + strings.Repeat("x", 300)} { // sans pays, inconnu, trop long
		pageContient(t, page(x), nil, []string{`id="bloquer"`})
	}

	// Le formulaire bloque, et ramène au pays choisi.
	code, _, h := b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/address")}, "action": {"confirmer"}, "ip": {"91.1.0.1", "91.1.0.3"}, "duree": {"auto"},
		"retour": {"/cybersecurity?vue=adresses&pays=DE&periode=7j#pays"}})
	if code != http.StatusSeeOther || h.Get("Location") != "/cybersecurity?pays=DE&periode=7j&vue=adresses#pays" {
		t.Errorf("%d %s", code, h.Get("Location"))
	}
	pageContient(t, page("&pays=DE&reseau="+nom), []string{"Déjà bloquées : 2."}, []string{`value="91.1.0.1" checked`})

	// Liste de blocage éteinte : le dire, sans formulaire.
	r = b.c.lireBlocage(t.Context())
	r.Actif = false
	_ = b.c.ecrireBlocage(t.Context(), r, "test", "test", "", auj)
	if corps := page("&pays=DE&reseau=" + nom); strings.Contains(corps, `id="bloquer"`) {
		pageContient(t, corps, []string{"La liste de blocage n&#39;est pas activée."}, []string{"Bloquer les adresses cochées"})
	}

	// Les ports, tous puis d'un pays.
	b.executer(t, `INSERT INTO heures(heure, genre, a, b, n) VALUES (?, 'x', 'CN', 'tcp/23', 5)`, auj.Unix()/3600*3600)
	pageContient(t, page("&cote=arretees"), []string{"Ports les plus visés", "<code>tcp/23</code> TELNET</span><b>5</b>", "<code>tcp/22</code> SSH</span><b>1</b>", "/blocked-flows?periode=24h&amp;port=tcp%2F23"}, nil)
	pageContient(t, page("&cote=arretees&pays=CN"), []string{"Chine : paquets arrêtés", "tcp/23"}, []string{"<code>tcp/22"})
	pageContient(t, page(""), nil, []string{"Ports les plus visés"})
}

func TestRetourAttaques(t *testing.T) {
	for x, veut := range map[string]string{
		"/cybersecurity?vue=adresses": "/cybersecurity?vue=adresses",
		"/cybersecurity?vue=adresses&cote=arretees&pays=DE&reseau=X&x=%0d%0a#adresses": "/cybersecurity?cote=arretees&pays=DE&vue=adresses#adresses",
		"/cybersecurity?vue=adresses&pays=%0d%0aA#<b>":                                 "/cybersecurity?vue=adresses",
		"/cybersecurity?vue=rapport":                                                   "",
		"//ailleurs.example/cybersecurity?vue=adresses":                                "",
		"https://ailleurs.example/cybersecurity?vue=adresses":                          "",
		"/cybersecurity/../users?vue=adresses":                                         "",
		"":                                                                             "",
	} {
		if a, ok := retourAttaques(x); a != veut || ok != (veut != "") {
			t.Errorf("%q : %q", x, a)
		}
	}
}

// D'où viennent les attaques, dans le rapport du mois (SPEC § 516).
func TestRapportOrigines(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.geoEssai(t)
	ssh, err := fluxbloques.NouveauxEchecsSSH(t.Context(), b.db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	b.c.opt.Flux = &fluxbloques.Flux{SSH: ssh}
	auj := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	poser := func(jours int, ip string) {
		b.executer(t, `INSERT OR IGNORE INTO ssh_echecs(jour, ip, machine, n) VALUES (?, ?, 'web1', 3)`, debutJour(auj)-int64(jours)*86400, ip)
	}
	for i := range 4 {
		poser(1, fmt.Sprint("91.1.0.", i+1))
	}
	poser(0, "91.1.0.1") // revient : une fois par jour
	poser(1, "111.0.0.1")
	poser(5, "81.0.0.1")
	r := rapportMois{Mois: "2026-06"}
	b.c.attaquesRapport(t.Context(), &r, auj)
	hier := r.Jours["2026-06-19"]
	if hier.Adresses != 5 || hier.Pays["DE"] != 4 || hier.Pays["CN"] != 1 || hier.Reseaux["Exemple <Cloud>"] != 4 || !hier.Vu || !r.Jours["2026-06-17"].Vu || len(r.Jours) != joursCompares {
		t.Fatalf("%+v", r.Jours)
	}
	// Une heure après, un jour ancien n'est plus relu ; des lignes effacées
	// n'enlèvent rien.
	b.executer(t, `DELETE FROM ssh_echecs`)
	poser(4, "111.0.0.9")
	b.c.attaquesRapport(t.Context(), &r, auj.Add(time.Hour))
	if x := r.Jours; x["2026-06-19"].Adresses != 5 || x["2026-06-16"].Adresses != 0 || x["2026-06-15"].Adresses != 1 {
		t.Errorf("%+v", x)
	}
	// Le 2 du mois : les derniers jours de mai vont dans le rapport de mai.
	m := rapportMois{Mois: "2026-05"}
	auj = time.Date(2026, 6, 2, 1, 0, 0, 0, time.UTC)
	b.executer(t, `DELETE FROM ssh_echecs`)
	poser(2, "91.1.0.1")
	poser(0, "91.1.0.2")
	b.c.attaquesRapport(t.Context(), &m, auj)
	if len(m.Jours) != joursCompares-2 || m.Jours["2026-05-31"].Adresses != 1 {
		t.Errorf("mai : %+v", m.Jours)
	}

	// Deux mois entiers : comparés.
	t1 := b.h.maintenant()
	debut, _, _ := bornesMois(t1.In(fuseau.Load()).AddDate(0, 0, -t1.Day()).Format("2006-01"))
	un, deux := debut.Format("2006-01"), debut.AddDate(0, 0, -5).Format("2006-01")
	ecrire := func(mois, premier string, n int) {
		b.executer(t, `INSERT OR REPLACE INTO cyber_rapports(mois, ecrit_le, document) VALUES (?, 1, ?)`, mois,
			fmt.Sprintf(`{"mois":%q,"fini":true,"jours":{"%[1]s-%s":{"adresses":%d,"pays":{"DE":%[3]d,"CN":1},"reseaux":{"Exemple <Cloud>":2},"vu":true}}}`, mois, premier, n))
	}
	ecrire(un, "01", 40)
	ecrire(deux, "01", 30)
	_, corps, _ := b.get(cl, "/cybersecurity?vue=rapport&mois="+un)
	pageContient(t, corps, []string{"D'où viennent les attaques", "Allemagne</td><td class=\"nombre\">40</td><td class=\"nombre doux\">30</td>", "Exemple &lt;Cloud&gt;", "Adresses passées par le pare-feu"}, []string{"Compté depuis le"})
	// Le mois d'avant a commencé en cours de route : pas de comparaison.
	ecrire(deux, "12", 30)
	_, corps, _ = b.get(cl, "/cybersecurity?vue=rapport&mois="+un)
	pageContient(t, corps, []string{"Allemagne</td><td class=\"nombre\">40</td></tr>"}, nil)
	_, corps, _ = b.get(cl, "/cybersecurity?vue=rapport&mois="+deux)
	pageContient(t, corps, []string{"Compté depuis le"}, nil)
}

// Suite d'un blocage (SPEC § 517) : compté dès le lendemain, avec ce qui passe
// encore et ce qui reste à bloquer.
func TestSuiviReseau(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.geoEssai(t)
	ssh, err := fluxbloques.NouveauxEchecsSSH(t.Context(), b.db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	b.c.opt.Flux = &fluxbloques.Flux{SSH: ssh}
	t0 := b.h.maintenant()
	poser := func(jours int, ip, machine string) {
		t.Helper()
		b.executer(t, `INSERT OR IGNORE INTO ssh_echecs(jour, ip, machine, n) VALUES (?, ?, ?, 3)`, debutJour(t0)+int64(jours)*86400, ip, machine)
	}
	poser(0, "91.1.0.1", "web1")
	poser(0, "91.1.0.2", "web1")
	poser(0, "91.1.0.3", "web1") // pas cochée
	bloquer := func(nom string, ips ...string) {
		t.Helper()
		if code, _, h := b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/address")}, "action": {"confirmer"}, "ip": ips, "duree": {"auto"}, "reseau": {nom},
			"retour": {"/cybersecurity?vue=adresses"}}); code != http.StatusSeeOther || h.Get("Location") != "/cybersecurity?vue=adresses" {
			t.Fatal(code, h.Get("Location"))
		}
	}
	lire := func() []reseauSuivi {
		t.Helper()
		l, err := b.c.lireReseauxSuivis(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	tour := func(x time.Time) []reseauSuivi {
		t.Helper()
		if err := b.c.tourReseauxSuivis(t.Context(), x); err != nil {
			t.Fatal(err)
		}
		return lire()
	}
	page := func() string {
		_, corps, _ := b.get(cl, "/cybersecurity?vue=adresses")
		return corps
	}
	pageContient(t, page(), nil, []string{`id="suivis"`})
	bloquer("Inventé", "91.1.0.9") // nom d'aucune de ces adresses
	if l := lire(); len(l) != 0 {
		t.Fatalf("nom inventé suivi : %+v", l)
	}
	bloquer("Exemple <Cloud>", "91.1.0.1")
	bloquer("Exemple <Cloud>", "91.1.0.2") // le même jour : un seul blocage
	if l := tour(t0); len(l) != 1 || len(l[0].IPs) != 2 || l[0].Vu != 0 {
		t.Fatalf("%+v", l)
	}
	pageContient(t, page(), []string{`id="suivis"`, "Exemple &lt;Cloud&gt;", "à voir demain"}, []string{"<Cloud>"})

	// Le lendemain : une bloquée passe par web2, une autre est nouvelle.
	poser(1, "91.1.0.1", "web2")
	poser(1, "91.1.0.7", "web1")
	poser(1, "91.9.0.7", "web1") // autre réseau
	l := tour(t0.AddDate(0, 0, 1))
	if x := l[0]; x.Passees != 2 || x.ABloquer != 1 || x.Encore != 1 || x.Pays != "DE" || len(x.Machines) != 1 || x.Machines[0] != "web2" || len(x.IPs) != 2 {
		t.Fatalf("%+v", x)
	}
	pageContient(t, page(), []string{"bloquées, passent encore : 1", "web2", "pas bloquées : 1", "reseau=Exemple&#43;%3CCloud%3E"}, nil)
	// Une fois par heure seulement.
	poser(1, "91.1.0.8", "web1")
	if l := tour(t0.AddDate(0, 0, 1).Add(10 * time.Minute)); l[0].Passees != 2 {
		t.Errorf("recompté : %+v", l[0])
	}
	if l := tour(t0.AddDate(0, 0, 1).Add(time.Hour)); l[0].Passees != 3 {
		t.Errorf("pas recompté : %+v", l[0])
	}
	// Plus rien ; puis fin du suivi.
	b.executer(t, `DELETE FROM ssh_echecs`)
	if l := tour(t0.AddDate(0, 0, 9)); l[0].Passees != 0 || l[0].Vu == 0 || l[0].Pays != "" {
		t.Errorf("%+v", l[0])
	}
	pageContient(t, page(), []string{"plus rien"}, []string{"Les bloquer"})
	if l := tour(t0.AddDate(0, 0, 31)); len(l) != 0 {
		t.Errorf("suivi après 30 jours : %+v", l)
	}

	// « Ne plus suivre » : les adresses restent bloquées.
	bloquer("Exemple <Cloud>", "91.1.0.1")
	b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/address")}, "action": {"oublier_reseau"}, "reseau": {"Exemple <Cloud>"}})
	if l, _ := b.c.listeBlocage(t.Context(), t0); len(lire()) != 0 || !l.bloque("91.1.0.1") {
		t.Error("retrait du suivi")
	}
}
