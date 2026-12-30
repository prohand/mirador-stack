// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/cyber"
)

// bancBoites : un mailcow d'essai dont la liste des boîtes change.
func bancBoites(t *testing.T) (b *banc, c *http.Client, boites *string, tour func()) {
	t.Helper()
	b = nouveauBanc(t)
	boites = new(string)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/status/version"):
			fmt.Fprint(w, `{"version":"2026-11"}`)
		case strings.HasSuffix(r.URL.Path, "/mailbox/all"):
			if *boites == "" {
				w.WriteHeader(http.StatusInternalServerError)
			}
			fmt.Fprint(w, *boites)
		case strings.HasSuffix(r.URL.Path, "/alias/all"):
			fmt.Fprint(w, cmp.Or(b.alias, `[{"address":"compta@example.org","goto":"lea@example.org,bob@example.org","active":1},{"address":"rh@example.org","goto":"lea@example.org","active":1},{"address":"vieil-alias@example.org","goto":"lea@example.org","active":0}]`))
		case strings.HasSuffix(r.URL.Path, "/domain/all"):
			fmt.Fprint(w, cmp.Or(b.domaines, `[]`))
		default:
			fmt.Fprint(w, `[]`)
		}
	}))
	t.Cleanup(srv.Close)
	p := b.messagerie(t, srv)
	tour = func() {
		t.Helper()
		if err := p.Tour(t.Context(), b.h.maintenant(), true); err != nil {
			t.Fatal(err)
		}
	}
	c, _ = b.premierAdmin("admin", mdpAdmin)
	b.post(c, cheminMail, url.Values{"action": {"enregistrer"}, "genre": {"mailcow"}, "nom": {"mail1"}, "adresse": {srv.URL}, "cle_api": {"CLE-ESSAI-0001"}, "jours": {"30"}, "csrf": {b.csrf(c, cheminMailReglages)}})
	if len(p.Liste()) != 1 {
		t.Fatal("serveur de messagerie pas enregistré")
	}
	return b, c, boites, tour
}

func (b *banc) echecMail(t *testing.T, il time.Duration, compte, ip string, n int) {
	t.Helper()
	for i := range n {
		if _, err := b.c.opt.Messagerie.Liste()[0].DB.Exec(`INSERT INTO echecs(t, compte, ip, service) VALUES (?, ?, ?, 'imap')`, b.h.maintenant().Add(-il).Unix()-int64(i), compte, ip); err != nil {
			t.Fatal(err)
		}
	}
}

// Attaques : toutes les sources, une faute de frappe n'y est pas (SPEC § 487).
func TestAttaquesToutesSources(t *testing.T) {
	b, c, boites, tour := bancBoites(t)
	*boites = `[{"username":"alice@example.org","active":1}]`
	tour()
	m := b.h.maintenant()
	page := func() string {
		_, x, _ := b.get(c, "/cybersecurity?vue=adresses")
		return x
	}
	pageContient(t, page(), []string{"Aucune adresse insistante"}, []string{"Attaques web"})
	b.echecMail(t, time.Minute, "alice@example.org", "203.0.113.20", 6)
	b.echecMail(t, time.Minute, "alice@example.org", "203.0.113.21", 2)
	b.echecMail(t, time.Minute, "alice@example.org", "192.168.1.9", 30) // un téléphone du bureau
	x := page()
	pageContient(t, x, []string{"203.0.113.20", ">Messagerie</th>"}, []string{"203.0.113.21", "192.168.1.9", "Attaques web", ">Mirador</th>"})
	for range 7 {
		b.c.noterEchec("203.0.113.22", "x", "essai")
		b.c.noterEchec("192.168.1.8", "x", "essai")
	}
	e := &cyber.Evenements{DB: b.c.db, Journal: b.c.journal}
	e.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: "web1", Adresse: "203.0.113.23", Detail: "sql · x/ · 404", N: 40, Dernier: m.Add(-time.Hour)})
	e.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: "web1", Adresse: "203.0.113.24", Detail: "sql · x/ · 404", N: 40, Dernier: m.Add(-72 * time.Hour)})
	e.Ecrire(t.Context(), m)
	x = page()
	pageContient(t, x, []string{"203.0.113.22", "203.0.113.23", ">Mirador</th>", "Attaques web"}, []string{"203.0.113.24", "192.168.1.8"})
	if strings.Index(x, "203.0.113.23") > strings.Index(x, "203.0.113.22") {
		t.Error("ordre")
	}
}

// Boîte mail d'une personne partie : signalée jusqu'à sa fermeture.
func TestPersonneBoite(t *testing.T) {
	b, c, boites, tour := bancBoites(t)
	*boites = `[{"username":"lea@example.org","active":1},{"username":"lea2@example.org","active":2},{"username":"autre@example.org","active":1}]`
	tour()
	_, x, _ := b.get(c, pagePers)
	pageContient(t, x, []string{"Ses boîtes mail", `name="boite" value="lea@example.org"`}, []string{`value="lea2@example.org"`})
	envoyer := func(v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(c, pagePers))
		b.post(c, "/cybersecurity", v)
	}
	envoyer(url.Values{"action": {"personne-enregistrer"}, "nom": {"Léa"}, "boite": {"lea@example.org", "lea2@example.org"}})
	l := b.c.lirePersonnes(t.Context())
	if len(l) != 1 || len(l[0].Boites) != 2 {
		t.Fatalf("%+v", l)
	}
	id := l[0].ID
	uneHeure := func() { // les boîtes sont relues chaque heure ; la session reste ouverte
		for range 3 {
			b.h.avancer(21 * time.Minute)
			b.get(c, pagePers)
		}
	}
	points := func() []ligneCyber {
		return groupeDe(b.c.lirePointsCyber(t.Context(), b.h.maintenant()), titreParti).Lignes
	}
	if len(points()) != 0 {
		t.Error("présente, et déjà signalée")
	}
	envoyer(url.Values{"action": {"personne-depart"}, "personne": {id}})
	if g := points(); len(g) != 1 || g[0].Cle != "parti-boite|"+id+"|lea@example.org" || g[0].Machine != "" {
		t.Fatalf("%+v", g)
	}
	_, x, _ = b.get(c, pagePers+"&personne="+id)
	pageContient(t, x, []string{"1 à fermer", "La désactiver ou la supprimer", "connexion interdite", "lea@example.org"}, nil)
	if err := b.c.suivrePoints(t.Context(), b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	// Liste des boîtes illisible : la boîte reste ouverte.
	*boites = ""
	uneHeure()
	tour()
	if g := points(); len(g) != 1 {
		t.Errorf("lecture ratée : %+v", g)
	}
	// Supprimée du serveur : fermée.
	*boites = `[{"username":"autre@example.org","active":1}]`
	uneHeure()
	tour()
	if g := points(); len(g) != 0 {
		t.Errorf("supprimée : %+v", g)
	}
	_, x, _ = b.get(c, pagePers+"&personne="+id)
	pageContient(t, x, []string{"tout est fermé", "supprimée"}, []string{"à fermer</span>"})
	envoyer(url.Values{"action": {"personne-retour"}, "personne": {id}})
	if ls, _ := lirePointsSuivis(t.Context(), b.c, `WHERE cle LIKE 'parti-boite|%'`); len(ls) != 0 {
		t.Errorf("%+v", ls)
	}
	envoyer(url.Values{"action": {"personne-enregistrer"}, "nom": {"X"}, "boite": {"a|b"}})
	if l := b.c.lirePersonnes(t.Context()); len(l) != 1 {
		t.Errorf("%+v", l)
	}
}

// « Dans 30 jours » : le point part, puis revient partout.
func TestPointReporte(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	post := func(action string) {
		t.Helper()
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {action}, "cle": {"module|cve"}, "texte": {"Protections pas activées"}})
	}
	montre := func() bool {
		_, x, _ := b.get(c, "/cybersecurity")
		return strings.Contains(x, `value="module|cve"><input type="hidden" name="texte"`)
	}
	if !montre() {
		t.Fatal("point absent")
	}
	post("reporter")
	_, x, _ := b.get(c, "/cybersecurity")
	pageContient(t, x, []string{"1 point accepté", "revient le"}, nil)
	if montre() {
		t.Error("point reporté toujours montré")
	}
	post("remettre")
	if !montre() {
		t.Error("point pas remis")
	}
	post("reporter")
	l := b.c.lireCyberAcceptes(t.Context())
	if len(l) != 1 || l[0].Jusqu != l[0].Le+30*86400 {
		t.Fatalf("%+v", l)
	}
	if n := len(encoreAcceptes(l, b.h.maintenant().Add(30*unJour-time.Minute))); n != 1 {
		t.Error("revenu trop tôt")
	}
	b.h.avancer(30*unJour + time.Minute)
	if l := b.c.lireCyberAcceptes(t.Context()); len(l) != 0 {
		t.Errorf("toujours caché : %+v", l)
	}
}

// Rapport : messagerie du mois, et chiffres du mois d'avant.
func TestRapportCompare(t *testing.T) {
	b, c, boites, tour := bancBoites(t)
	*boites = `[]`
	tour()
	m := b.h.maintenant()
	debut, _, _ := bornesMois(m.In(fuseau.Load()).Format("2006-01"))
	avant := debut.AddDate(0, -1, 0).Format("2006-01")
	b.executer(t, `INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES (?, 1, ?)`, avant,
		fmt.Sprintf(`{"mois":%q,"fini":true,"nb_regles":9,"ouverts":4,"apparus":3,"jours":{"%[1]s-01":{"ssh":120,"flux":0,"mail":31},"%[1]s-28":{"ssh":1000,"flux":5}}}`, avant))
	b.echecMail(t, time.Minute, "x", "203.0.113.20", 12)
	r := rapportMois{Mois: m.UTC().Format("2006-01")}
	if err := b.c.joursRapport(t.Context(), &r, m); err != nil || r.Jours[m.UTC().Format("2006-01-02")].Mail != 12 {
		t.Fatalf("%+v (%v)", r.Jours, err)
	}
	v := b.c.vueRapport(t.Context(), "fr", "", m)
	jour := m.UTC().Day()
	ssh := 120
	if jour >= 28 {
		ssh = 1120
	}
	if a := v.Avant; !v.Messagerie || a.Nom == "" || a.Ouverts != 4 || a.Regles != 0 || a.SSH != ssh || a.Mail != 31 {
		t.Errorf("mois en cours : %+v", a)
	}
	_, x, _ := b.get(c, "/cybersecurity?vue=rapport")
	pageContient(t, x, []string{"Mots de passe de messagerie refusés", "mêmes jours", "En petit sous chaque chiffre"}, nil)
	// Le mois d'avant n'a rien avant lui : pas de comparaison.
	if v := b.c.vueRapport(t.Context(), "fr", avant, m); v.Avant.Nom != "" || v.Mail != 31 {
		t.Errorf("%+v", v.Avant)
	}
	// Mois suivant : le mois d'avant est figé, tout se compare.
	b.executer(t, `INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES (?, 1, '{"fini":true,"nb_regles":2}')`, debut.AddDate(0, -2, 0).Format("2006-01"))
	if v := b.c.vueRapport(t.Context(), "fr", avant, m); v.Avant.Regles != 2 {
		t.Errorf("mois fini : %+v", v.Avant)
	}
	// Mois d'avant suivi en partie seulement : rien.
	b.executer(t, `UPDATE cyber_rapports SET document = '{"fini":true,"nb_regles":2,"depuis":5}' WHERE mois != ?`, avant)
	if v := b.c.vueRapport(t.Context(), "fr", avant, m); v.Avant.Nom != "" {
		t.Errorf("mois entamé : %+v", v.Avant)
	}
}

// Chronologie d'une adresse : ses mots de passe de messagerie refusés.
func TestChronoMessagerie(t *testing.T) {
	b, c, boites, tour := bancBoites(t)
	*boites = `[]`
	tour()
	b.echecMail(t, time.Hour, "<b>alice@example.org", "203.0.113.20", 3)
	b.echecMail(t, 5*time.Hour, "alice@example.org", "203.0.113.20", 1)
	b.echecMail(t, 5*time.Hour, "bob@example.org", "203.0.113.20", 1)
	b.echecMail(t, 5*time.Hour, "bob@example.org", "203.0.113.21", 1)
	_, x, _ := b.get(c, "/cybersecurity?vue=chronologie&ip=203.0.113.20")
	pageContient(t, x, []string{"Mot de passe refusé", "3 essais ratés · &lt;b&gt;alice@example.org", "2 essais ratés · 2 boîtes visées", "mail1", "2 événements"}, []string{"<b>alice"})
	for _, s := range []string{"", "&ip=203.0.113.20&quoi=alertes", "&ip=203.0.113.20&machine=web1", "&ip=203.0.113.99"} {
		if _, x, _ := b.get(c, "/cybersecurity?vue=chronologie"+s); strings.Contains(x, "Mot de passe refusé") {
			t.Errorf("%q : ne devrait pas y être", s)
		}
	}
}
