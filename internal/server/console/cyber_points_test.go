// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/imagesdocker"
	"mirador-stack/internal/server/transparence"
)

// bancMesures : banc avec des métriques à l'heure m.
func bancMesures(t *testing.T, machines ...string) (b *banc, serie func(v float64, etq ...string)) {
	b = nouveauBanc(t)
	b.machinesApprouvees(t, machines...)
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	b.c.lecteur, b.mesures = alertes.NouveauLecteur(db, nil), db
	return b, func(v float64, etq ...string) {
		t.Helper()
		app := db.Appender(t.Context())
		if _, err := app.Append(0, labels.FromStrings(etq...), b.h.maintenant().Add(-30*time.Second).UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}

func (b *banc) executer(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := b.c.db.Exec(sql, args...); err != nil {
		t.Fatal(err)
	}
}

// reglerInterface : réglages de l'interface, en JSON.
func (b *banc) reglerInterface(t *testing.T, js string) {
	t.Helper()
	b.executer(t, `INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('interface', ?, 0, 't')`, js)
}

func groupeDe(p PointsCyber, titre string) (g groupeCyber) {
	for _, x := range p.Groupes {
		if x.Titre == titre {
			return x
		}
	}
	return g
}

// Âge d'un point, puis « réglé » (SPEC § 396) : jamais pour une machine
// muette, ni juste après un démarrage ; un retour rapide garde l'âge.
func TestAgeDesPoints(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	debut := b.h.maintenant()
	b.c.opt.Debut = debut.Add(-48 * time.Hour)
	vues := func(m time.Time, noms ...string) {
		for _, n := range noms {
			b.executer(t, `UPDATE machines SET vu_le = ? WHERE nom = ?`, m.Unix(), n)
		}
	}
	failles := func(noms ...string) {
		b.executer(t, `DELETE FROM cve_a_corriger`)
		for _, n := range noms {
			b.executer(t, `INSERT INTO cve_a_corriger(machine, cve, paquet) VALUES (?, 'CVE-2026-0001', 'openssl')`, n)
		}
	}
	suivre := func(m time.Time) {
		t.Helper()
		if err := b.c.suivrePoints(t.Context(), m); err != nil {
			t.Fatal(err)
		}
	}
	etat := func(machine string) (x pointSuivi) {
		t.Helper()
		ls, err := lirePointsSuivis(t.Context(), b.c, `WHERE machine = ? AND cle LIKE 'faille|%'`, machine)
		if err != nil || len(ls) > 1 {
			t.Fatal(ls, err)
		}
		if len(ls) == 1 {
			x = ls[0]
		}
		return x
	}
	b.executer(t, `INSERT INTO cve_exploitees(cve, ajoutee, rancon) VALUES ('CVE-2026-0001', '2026-12-01', 0)`)
	b.reglerInterface(t, `{"cve":true}`)
	failles("web1", "web2")
	vues(debut, "web1", "web2")
	suivre(debut)
	if x := etat("web1"); !x.AuMoins || x.Premiere != debut.Unix() {
		t.Fatalf("premier passage : %+v", x)
	}
	age := func(m time.Time) string {
		p := b.c.lirePointsCyber(t.Context(), m)
		b.c.datesPoints(t.Context(), i18n.FR, &p, m)
		for _, g := range p.Groupes {
			for _, l := range g.Lignes {
				if l.Machine == "web1" && strings.Contains(l.Texte+fmt.Sprint(l.Raisons), "openssl") {
					return l.Age
				}
			}
		}
		return "absent"
	}
	if a := age(debut.Add(time.Hour)); a != "" {
		t.Errorf("premier jour de suivi : %q", a)
	}
	if a := age(debut.Add(12 * unJour)); a != "depuis plus de 12 j" {
		t.Errorf("âge : %q", a)
	}
	// Corrigées : web1 répond, web2 est muette.
	failles()
	m := debut.Add(30 * time.Minute)
	vues(m, "web1")
	suivre(m)
	if etat("web1").RegleLe != 0 {
		t.Error("réglé au bout d'une demi-heure")
	}
	m = debut.Add(2 * time.Hour)
	vues(m, "web1")
	b.c.opt.Debut = m.Add(-time.Minute)
	suivre(m)
	if etat("web1").RegleLe != 0 {
		t.Error("réglé juste après un démarrage")
	}
	b.c.opt.Debut = debut.Add(-48 * time.Hour)
	suivre(m)
	if etat("web1").RegleLe != m.Unix() || etat("web2").RegleLe != 0 {
		t.Errorf("réglé : %+v ; muette : %+v", etat("web1"), etat("web2"))
	}
	if ls, n := b.c.pointsRegles(t.Context(), m); n != 1 || ls[0].Machine != "web1" {
		t.Errorf("liste : %+v", ls)
	}
	// Revenu dix heures après : le même point. Deux jours après : un neuf.
	failles("web1")
	suivre(m.Add(10 * time.Hour))
	if x := etat("web1"); x.RegleLe != 0 || x.Premiere != debut.Unix() {
		t.Errorf("rechute : %+v", x)
	}
	failles()
	m = m.Add(20 * time.Hour)
	vues(m, "web1")
	suivre(m)
	failles("web1")
	neuf := m.Add(48 * time.Hour)
	suivre(neuf)
	if x := etat("web1"); x.Premiere != neuf.Unix() || x.AuMoins {
		t.Errorf("nouveau point : %+v", x)
	}
	if a := age(neuf.Add(time.Minute)); a != "nouveau" {
		t.Errorf("âge d'un point neuf : %q", a)
	}
	// Fonction éteinte : oublié, pas « réglé ».
	b.reglerInterface(t, `{}`)
	failles()
	m = neuf.Add(3 * time.Hour)
	vues(m, "web1", "web2")
	suivre(m)
	if x := etat("web1"); x.Cle != "" {
		t.Errorf("fonction éteinte : %+v", x)
	}
}

// Un point accepté puis disparu n'est pas « réglé ».
func TestPointAccepteOublie(t *testing.T) {
	b, serie := bancMesures(t, "pc1")
	debut := b.h.maintenant()
	b.c.opt.Debut = debut.Add(-48 * time.Hour)
	serie(0, "__name__", "mirador_windows_antivirus_ok", "instance", "pc1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {"win-av|pc1"}, "texte": {"x"}, "sujet": {"windows"}, "par": {"machine"}})
	if err := b.c.suivrePoints(t.Context(), debut); err != nil {
		t.Fatal(err)
	}
	lire := func() []pointSuivi {
		ls, err := lirePointsSuivis(t.Context(), b.c, `WHERE cle = 'win-av|'`)
		if err != nil {
			t.Fatal(err)
		}
		return ls
	}
	if ls := lire(); len(ls) != 1 || !ls[0].Accepte {
		t.Fatalf("%+v", ls)
	}
	b.h.avancer(3 * time.Hour)
	m := b.h.maintenant()
	b.executer(t, `UPDATE machines SET vu_le = ?`, m.Unix())
	if err := b.c.suivrePoints(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if ls := lire(); len(ls) != 0 {
		t.Errorf("%+v", ls)
	}
	if _, n := b.c.pointsRegles(t.Context(), m); n != 0 {
		t.Errorf("%d réglés", n)
	}
}

func TestCleDeSuivi(t *testing.T) {
	for _, x := range []struct {
		l         ligneCyber
		mach, cle string
	}{
		{ligneCyber{Cle: "ct|web1|base|privilegie"}, "web1", "ct|base"},
		{ligneCyber{Cle: "sudo|web1|bob|/bin/x"}, "web1", "sudo|bob"},
		{ligneCyber{Cle: "mail!|example.org|SPF"}, "", "mail|example.org"},
		{ligneCyber{Cle: "mail|example.org|SPF,DKIM"}, "", "mail|example.org"},
		{ligneCyber{Cle: "win-av|pc1"}, "pc1", "win-av|"},
		{ligneCyber{Cle: "module|cve"}, "", ""},
		{ligneCyber{Machine: "web1", Suivi: "redemarrer"}, "web1", "redemarrer"},
		{ligneCyber{}, "", ""},
	} {
		if m, k := cleDeSuivi(x.l); m != x.mach || k != x.cle {
			t.Errorf("%+v : %q, %q", x.l, m, k)
		}
	}
}

// Filtre par sujet, rangement par machine (SPEC § 401).
func TestRangementCyber(t *testing.T) {
	p := PointsCyber{Groupes: []groupeCyber{
		{Sujet: "majs", Gravite: "erreur", Titre: "A", Lignes: []ligneCyber{{Machine: "web2"}}},
		{Sujet: "acces", Gravite: "attention", Titre: "B", Lignes: []ligneCyber{{Machine: "web1"}, {Machine: "web1"}, {Machine: "web2"}}},
		{Sujet: "domaines", Gravite: "erreur", Titre: "C", Lignes: []ligneCyber{{Objet: "example.org"}}},
		{Sujet: "reglages", Gravite: "info", Titre: "D", Lignes: []ligneCyber{{Texte: "x"}}},
	}}
	r := rangerPoints(i18n.FR, p, "", false)
	if len(r.Sujets) != 4 || r.N != 5 || len(r.Blocs) != 3 || r.Blocs[0].N != 2 || r.LienMachine != "/cybersecurity?par=machine" || r.Tous != "/cybersecurity" {
		t.Errorf("%+v", r)
	}
	r = rangerPoints(i18n.FR, p, "acces", true)
	if len(r.Blocs) != 2 || r.Blocs[0].Machine != "web1" || r.Blocs[0].N != 2 || r.LienMachine != "/cybersecurity?sujet=acces" || r.Tous != "/cybersecurity?par=machine" {
		t.Errorf("%+v", r)
	}
	r = rangerPoints(i18n.FR, p, "", true)
	if len(r.Blocs) != 3 || r.Blocs[0].Machine != "web2" || r.Blocs[0].Gravite != "erreur" || r.Blocs[2].Machine != "" {
		t.Errorf("%+v", r.Blocs)
	}
	if s, par := choixPoints(url.Values{"sujet": {"<x>"}, "par": {"rien"}}); s != "" || par {
		t.Error("valeurs inconnues gardées")
	}
}

// Clés SSH (§ 398), Windows (§ 399), images Docker (§ 400) : points et pages.
func TestSourcesCyber(t *testing.T) {
	b, serie := bancMesures(t, "web1", "web2", "pc1")
	m := b.h.maintenant()
	const cle, faible = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	for taille, x := range map[string]string{"256": "C", "384": "D"} { // § 576 : seule la 256 est à remplacer
		serie(1, "__name__", "mirador_cle_ssh_info", "instance", "web1", "compte", "eve", "genre", "ecdsa", "taille", taille, "empreinte", "SHA256:"+strings.Repeat(x, 43))
	}
	for _, x := range [][4]string{{"web1", "root", "ed25519", cle}, {"web2", "alice", "ed25519", cle}, {"web1", "bob", "rsa", faible}} {
		serie(1, "__name__", "mirador_cle_ssh_info", "instance", x[0], "compte", x[1], "genre", x[2], "taille", map[string]string{"rsa": "1024", "ed25519": "256"}[x[2]], "empreinte", x[3])
	}
	serie(0, "__name__", "mirador_windows_antivirus_ok", "instance", "pc1")
	serie(float64(m.Add(-20*unJour).Unix()), "__name__", "mirador_windows_antivirus_signatures_timestamp_seconds", "instance", "pc1")
	serie(0, "__name__", "mirador_windows_disque_chiffre", "instance", "pc1")
	serie(1, "__name__", "node_docker_container_info", "instance", "web1", "name", "site", "image", "nginx:1", "image_id", "sha256:vieux")
	serie(1, "__name__", "node_docker_container_running", "instance", "web1", "name", "site", "state", "running")
	serie(1, "__name__", "node_uname_info", "instance", "web1", "machine", "x86_64")
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 't')`, "images.resultats",
		fmt.Sprintf(`{"nginx:1":{"le":%d,"essai":1,"empreinte":"sha256:n","connues":["sha256:neuf"],"archs":["amd64"]}}`, m.Unix()))
	points := func(titre string) string {
		var out []string
		for _, l := range groupeDe(b.c.lirePointsCyber(t.Context(), m), titre).Lignes {
			out = append(out, l.Machine+" "+l.Objet)
		}
		return strings.Join(out, ", ")
	}
	const img = "Images Docker : une version plus récente est publiée"
	if x := points(img); x != "" {
		t.Errorf("images sans le réglage : %q", x)
	}
	b.reglerInterface(t, `{"images_docker":true}`)
	b.c.opt.Images = &imagesdocker.Suivi{DB: b.c.db}
	for titre, voulu := range map[string]string{"Clés SSH trop faibles": "web1 bob", "Clés SSH à remplacer avant fin 2027": " AAAAAAAAAAAA,  CCCCCCCCCCCC", "Windows : antivirus arrêté": "pc1 ", "Windows : disque pas chiffré": "pc1 ",
		"Windows : antivirus pas à jour depuis une semaine": "", // déjà dit : arrêté
		img: "web1 site"} {
		if x := points(titre); x != voulu {
			t.Errorf("%s : %q", titre, x)
		}
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	const acces = "/cybersecurity?vue=connexions"
	_, corps, _ := b.get(c, acces)
	pageContient(t, corps, []string{"AAAAAAAAAAAA", "RSA 1024", "trop faible", "Ed25519 <small class=\"doux\">à remplacer avant fin 2027", "ECDSA 384</td>", "(alice)", "Donner un nom"}, nil)
	nommer := func(emp, nom string) {
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, acces)}, "action": {"cle"}, "empreinte": {emp}, "nom": {nom}})
	}
	nommer(cle, "portable <b>de Léa")
	nommer("SHA256:court", "refusée")
	_, corps, _ = b.get(c, acces)
	pageContient(t, corps, []string{"portable &lt;b&gt;de Léa", "Renommer"}, []string{"refusée"})
	nommer(cle, "")
	_, corps, _ = b.get(c, acces)
	pageContient(t, corps, nil, []string{"portable &lt;b&gt;"})
	_, corps, _ = b.get(c, "/containers")
	pageContient(t, corps, []string{"version plus récente publiée"}, nil)
}

// Sauvegardes (§ 397) : rien de connu, un seul point ; sinon un par machine.
func TestSauvegardesCyber(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	m := b.h.maintenant()
	titres := func(t0 time.Time) string {
		var out []string
		for _, g := range b.c.sauvegardesCyber(t.Context(), t0) {
			for _, l := range g.Lignes {
				out = append(out, g.Titre+" "+l.Machine)
			}
		}
		return strings.Join(out, ", ")
	}
	if x := titres(m); x != "Aucune sauvegarde connue " {
		t.Errorf("%q", x)
	}
	b.executer(t, `DELETE FROM machines WHERE nom != ''`)
	if x := titres(m.Add(time.Minute)); x != "Aucune sauvegarde connue " {
		t.Errorf("pas gardé dix minutes : %q", x)
	}
	if x := titres(m.Add(11 * time.Minute)); x != "" {
		t.Errorf("%q", x)
	}
}

// Page Domaines : DNS changé, certificats, compte en lecture seule.
func TestPageDomainesDNS(t *testing.T) {
	b, serie := bancMesures(t, "web1")
	m := b.h.maintenant()
	serie(float64(m.Add(5*unJour).Unix()), "__name__", "mirador_sonde_certificat_fin_timestamp_seconds", "sonde", "Site", "cible", "https://www.example.org/x")
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	b.c.opt.Certificats = &transparence.Suivi{DB: b.c.db, Journal: b.c.journal}
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', '["example.org"]', 0, 't'), ('dns_public.resultats', ?, 0, 't'), (?, ?, 0, 't')`,
		fmt.Sprintf(`{"edition":3,"le":%[1]d,"domaines":{"example.org":{"spf":{"etat":"ok","texte":"x"},"dkim":{"etat":"ok","texte":"x"},"dmarc":{"etat":"attention","texte":"absent"},
			"changements":[{"le":%[1]d,"quoi":"NS","avant":"ns1.example.net","apres":"ns9.voleur.example"}]}}}`, m.Add(-time.Hour).Unix()),
		"transparence.resultats", fmt.Sprintf(`{"example.org":{"le":%[1]d,"appris":1,"nouveaux":[{"id":"7","vu":%[1]d,"fin":%[2]d,"autorite":"Autorité X","noms":["www.example.org"],"raison":%[3]q}]}}`,
			m.Unix(), m.Add(60*unJour).Unix(), transparence.RaisonAutorite))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminDomaines)
	pageContient(t, corps, []string{"<b>example.org</b>", `title="www.example.org">dans `, "ns9.voleur.example", "DMARC", `href="/settings/features#certificats"`}, []string{"Autorité X"})
	_, corps, _ = b.get(c, "/cybersecurity?sujet=domaines")
	pageContient(t, corps, []string{"Serveurs DNS d&#39;un domaine changés", "depuis 1 h"}, []string{"Autorité X"})
	b.reglerInterface(t, `{"certificats":true}`)
	_, corps, _ = b.get(c, cheminDomaines)
	pageContient(t, corps, []string{"Autorité X", transparence.RaisonAutorite}, []string{`href="/settings/features#certificats"`})
	_, corps, _ = b.get(c, "/cybersecurity")
	pageContient(t, corps, []string{"Certificats créés par une autorité jamais vue"}, nil)
	// Remis comme avant : plus rien à traiter.
	x := dnspublic.Domaine{Changements: []dnspublic.Changement{{Le: 1, Quoi: "NS", Avant: "a", Apres: "b"}, {Le: 2, Quoi: "NS", Avant: "b", Apres: "a"}}}
	if _, ok := dernierNS(x); ok {
		t.Error("serveurs remis comme avant : encore signalé")
	}
}

// Chronologie : filtre par genre ; l'ancien onglet y mène.
func TestChronoQuoi(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	b.executer(t, `INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, 'droits', 'alice ajouté au groupe sudo')`, b.h.maintenant().Add(-50*time.Hour).Unix())
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for u, vu := range map[string]bool{"vue=changements": true, "vue=chronologie&quoi=changements&periode=7j": true, "vue=chronologie&quoi=alertes&periode=7j": false, "vue=chronologie&periode=7j": true, "vue=chronologie": false} {
		_, corps, _ := b.get(c, "/cybersecurity?"+u)
		if strings.Contains(corps, "alice ajouté au groupe sudo") != vu {
			t.Errorf("%s : %v attendu", u, vu)
		}
	}
}
