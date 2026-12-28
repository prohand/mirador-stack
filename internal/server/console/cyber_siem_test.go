// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/logalertes"
	"mirador-stack/internal/server/stockage"
)

// jetonHasard : jeton de session, tiré au hasard ; il peut contenir « db1 ».
var jetonHasard = regexp.MustCompile(`(csrf(?:" value)?=")[0-9a-f]{32,}`)

func pageContient(t *testing.T, corps string, oui []string, non []string) {
	t.Helper()
	for _, x := range oui {
		if !strings.Contains(corps, x) {
			t.Errorf("%q absent", x)
		}
	}
	corps = jetonHasard.ReplaceAllString(corps, "$1")
	for _, x := range non {
		if strings.Contains(corps, x) {
			t.Errorf("%q en trop", x)
		}
	}
}

// TestChronologie (SPEC § 352) : une machine, une adresse, sans puis avec les
// essais ratés.
func TestChronologie(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	e := &cyber.Evenements{DB: b.c.db, Journal: b.c.journal}
	noter := func(typ, machine, ip, compte, detail string, n int, il time.Duration) {
		e.Noter(cyber.Evenement{Type: typ, Machine: machine, Adresse: ip, Compte: compte, Detail: detail, N: n, Dernier: m.Add(-il)})
	}
	noter(cyber.SSHRate, "web1", "203.0.113.7", "", "", 42, 3*time.Hour)
	noter(cyber.Entree, "web1", "203.0.113.7", "alice", cyber.RaisonNouvelle+", "+cyber.RaisonEchecs, 1, 2*time.Hour)
	noter(cyber.Sudo, "web1", "", "alice", "/usr/bin/<b>", 1, 100*time.Minute)
	noter(cyber.WebAttaque, "web2", "198.51.100.9", "", "sql · site.example/ · 404", 7, time.Hour)
	noter(cyber.Horaire, "web1", "203.0.113.7", "alice", "", 1, 2*time.Hour)
	e.Ecrire(t.Context(), m)
	if _, err := b.c.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, ?, 'alice ajouté au groupe sudo')`, m.Add(-90*time.Minute).Unix(), changements.Droits); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, "/cybersecurity?vue=chronologie&machine=web1")
	pageContient(t, corps, []string{"Connexion suspecte", "alice · adresse nouvelle, après beaucoup d&#39;essais ratés", "alice a lancé /usr/bin/&lt;b&gt; en root", "alice ajouté au groupe sudo"},
		[]string{"42 essais ratés", "injection SQL", "<b> en root"})
	_, corps, _ = b.get(c, "/cybersecurity?vue=chronologie&tout=1")
	pageContient(t, corps, []string{"42 essais ratés", "injection SQL · site.example/ · 404"}, nil)
	_, corps, _ = b.get(c, "/cybersecurity?vue=chronologie&ip=203.0.113.7")
	pageContient(t, corps, []string{"42 essais ratés", "Connexion suspecte"}, []string{"injection SQL", "groupe sudo"})
	_, corps, _ = b.get(c, "/cybersecurity?vue=chronologie&ip=abc")
	pageContient(t, corps, []string{"adresse IP illisible"}, []string{"Connexion suspecte"})
	// Par moment d'une attaque (SPEC § 514).
	_, corps, _ = b.get(c, "/cybersecurity?vue=chronologie&machine=web1&etape=TA0003")
	pageContient(t, corps, []string{"alice ajouté au groupe sudo", "Installation durable · T1098", `aria-current="true"`}, []string{"adresse nouvelle", "en root"})
	_, corps, _ = b.get(c, "/cybersecurity?vue=chronologie&machine=web1&etape=%3Cb%3E")
	pageContient(t, corps, []string{"alice ajouté au groupe sudo", "adresse nouvelle"}, []string{"<b>\""})
	_, corps, _ = b.get(c, "/address?ip=203.0.113.7")
	pageContient(t, corps, []string{`href="/cybersecurity?ip=203.0.113.7&amp;periode=7j&amp;vue=chronologie"`}, nil)
}

// TestAlertesLogsPage (SPEC § 354) : créer, compter, modifier, mettre en
// pause, supprimer.
func TestAlertesLogsPage(t *testing.T) {
	b := nouveauBanc(t)
	s := &logalertes.Suivi{}
	b.c.opt.LogAlertes = s
	c, _ := b.premierAdmin("admin", mdpAdmin)
	t0 := b.h.maintenant()
	_, corps, _ := b.get(c, "/logs/alerts?requete="+url.QueryEscape("q=refused&level=err&periode=1h&vue=groupes"))
	pageContient(t, corps, []string{"Nouvelle alerte", `value="level=err&amp;q=refused"`, "<code>level=err</code>"}, nil)
	post := func(v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(c, "/logs/alerts"))
		b.post(c, "/logs/alerts", v)
	}
	nb := func() (n int) { _ = b.c.db.QueryRow(`SELECT count(*) FROM alertes_logs`).Scan(&n); return n }
	bonne := func() url.Values {
		return url.Values{"action": {"ajouter"}, "nom": {"Refus"}, "requete": {"q=refused&level=err"}, "seuil": {"2"}, "minutes": {"5"}, "gravite": {"warning"}}
	}
	for k, x := range map[string]string{"nom": "", "requete": "periode=1h", "seuil": "0", "minutes": "7", "gravite": "autre"} {
		v := bonne()
		v.Set(k, x)
		if post(v); nb() != 0 {
			t.Fatalf("%s=%q accepté", k, x)
		}
	}
	post(bonne())
	post(bonne()) // même nom : refusé
	if nb() != 1 {
		t.Fatalf("%d alertes", nb())
	}
	envoyer := func() {
		for range 3 {
			s.Lignes([]stockage.Ligne{{T: t0.UnixMilli(), Msg: "refused", Champs: map[string]string{"host": "web1", "level": "err"}}}, t0)
		}
	}
	envoyer()
	if d := s.Depassements(t0); len(d) != 1 || d[0].Machine != "web1" || d[0].N != 3 {
		t.Fatalf("pas comptées : %+v", d)
	}
	_, corps, _ = b.get(c, "/logs/alerts")
	pageContient(t, corps, []string{"web1 : 3", "2 lignes en 5 min"}, nil)
	v := bonne()
	v.Set("action", "modifier")
	v.Set("id", "1")
	v.Set("seuil", "4")
	post(v)
	if envoyer(); len(s.Depassements(t0)) != 0 {
		t.Error("modifiée : compteurs pas remis à zéro")
	}
	post(url.Values{"action": {"basculer"}, "id": {"1"}})
	_, corps, _ = b.get(c, "/logs/alerts")
	pageContient(t, corps, []string{"en pause", "Reprendre"}, nil)
	post(url.Values{"action": {"supprimer"}, "id": {"1"}})
	if nb() != 0 {
		t.Error("pas supprimée")
	}
	_, corps, _ = b.get(c, "/logs?q=sshd")
	pageContient(t, corps, []string{"Alerter sur cette recherche", "/logs/alerts?requete="}, nil)
}

// TestSuiviIncident (SPEC § 360) : pris en charge, clos avec une note, puis
// rouvert par une nouvelle alerte.
func TestSuiviIncident(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	alerte := func(regle string, il time.Duration) {
		t.Helper()
		if _, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume) VALUES (?, '{"instance":"web1"}', 'warning', 'active', ?, ?, 'r')`,
			regle, m.Add(-il).UnixMilli(), m.Add(-il).UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	alerte("SudoRefuse", 5*time.Minute)
	agir := func(action, note string) {
		b.post(c, "/incidents/1", url.Values{"csrf": {b.csrf(c, "/incidents/1")}, "action": {action}, "note": {note}})
	}
	etat := func(veut string) {
		t.Helper()
		_, corps, _ := b.get(c, "/incidents")
		pageContient(t, corps, []string{fmt.Sprintf(`">%s</span>`, veut)}, nil)
	}
	etat("Ouvert")
	agir("encours", "")
	etat("En cours de traitement")
	agir("clos", "fausse alerte")
	etat("Clos")
	_, corps, _ := b.get(c, "/incidents/1")
	pageContient(t, corps, []string{"Incident pris en charge", "Incident clos", "fausse alerte", "Rouvrir"}, []string{"Je m&#39;en occupe"})
	_, corps, _ = b.get(c, "/incidents?etat=clos")
	pageContient(t, corps, []string{`href="/incidents/1"`}, nil)
	agir("", "") // rien : refusé
	var n int
	if _ = b.c.db.QueryRow(`SELECT count(*) FROM notes_incidents`).Scan(&n); n != 3 {
		t.Errorf("%d notes", n)
	}
	alerte("CompteModifie", -2*time.Second)
	b.h.avancer(3 * time.Second)
	etat("Ouvert")
}
