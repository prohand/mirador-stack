// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/fluxbloques"
)

// blocagesEssai : des blocages enregistrés comme par le serveur.
func (b *banc) blocagesEssai(t *testing.T, ips ...string) *fluxbloques.Magasin {
	t.Helper()
	m, err := fluxbloques.Nouveau(t.Context(), fluxbloques.Options{DB: b.db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range ips {
		m.Recevoir("fw", protocole.FluxBloque{IP: netip.MustParseAddr(ip), Proto: "tcp", Port: 22, N: 1}, b.h.maintenant())
	}
	b.c.opt.Flux = &fluxbloques.Flux{Entrants: m}
	return m
}

// Carte des attaques (SPEC § 510) : chaque adresse compte une fois, du bon
// côté du pare-feu, et les filtres portent sur toute la liste.
func TestCarteAttaques(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(suite string) string {
		t.Helper()
		code, corps, _ := b.get(cl, "/cybersecurity?vue=adresses"+suite)
		if code != http.StatusOK {
			t.Fatal(suite, code)
		}
		return corps
	}
	pageContient(t, page(""), []string{"D&#39;où viennent les attaques", `href="/cybersecurity/live"`, "Aucune adresse insistante depuis hier."}, nil)

	m := b.blocagesEssai(t, "203.0.113.1", "203.0.113.2", "203.0.113.30")
	m.Ecrire(t.Context(), true)
	e := &cyber.Evenements{DB: b.c.db, Journal: b.c.journal}
	for i := range 12 {
		e.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: "web1", Adresse: "203.0.113." + strconv.Itoa(30+i), Detail: "sql · x/ · 404", N: 2, Dernier: b.h.maintenant()})
	}
	e.Ecrire(t.Context(), b.h.maintenant())
	for range 7 {
		b.c.noterEchec("203.0.113.90", "x", "essai")
	}
	b.c.noterEchec("203.0.113.91", "x", "essai") // une faute de frappe
	// 12 par un site web, 1 par mirador ; 203.0.113.30, bloquée ailleurs, ne
	// compte pas deux fois.
	corps := page("")
	pageContient(t, corps, []string{"<b>13</b><span>", "adresses ont passé le pare-feu", "<b>2</b><span>", "arrêtées par le pare-feu", "Attaques sur un site web", "Connexions à mirador"}, []string{"203.0.113.91", "Alertes CrowdSec"})
	if n := strings.Count(corps, `class="adresse-ip`) + strings.Count(corps, "/address?ip="); n == 0 {
		t.Error("tableau vide")
	}
	// Un genre choisi : appliqué avant de couper la liste à dix.
	corps = page("&par=mirador")
	pageContient(t, corps, []string{"203.0.113.90", `aria-current="true"`, "Retirer ce filtre"}, []string{"203.0.113.31"})
	corps = page("&par=web")
	for i := range 12 {
		if !strings.Contains(corps, "203.0.113."+strconv.Itoa(30+i)) {
			t.Errorf("adresse %d absente", 30+i)
		}
	}
	pageContient(t, page("&pays=DE"), []string{"Allemagne", "Aucune adresse avec ce filtre."}, []string{"203.0.113.31"})
	pageContient(t, page("&par=%3Cb%3E&pays=%3Cb%3E"), []string{"203.0.113.90"}, []string{"<b><b>", "Retirer ce filtre"})
}

// Une adresse a passé le pare-feu si un service l'a vue, pas pour deux mots de
// passe refusés ni pour un balayage de ports.
func TestAdressePasse(t *testing.T) {
	for i, x := range []struct {
		a    adresseCyber
		veut bool
	}{
		{adresseCyber{N: 5000}, false}, {adresseCyber{SSH: 1}, true}, {adresseCyber{Web: 1}, true}, {adresseCyber{Mail: 2, Mirador: 2}, false},
		{adresseCyber{Mail: 3, Mirador: 2}, true}, {adresseCyber{CS: 4}, false}, {adresseCyber{CS: 4, CSPasse: true}, true},
	} {
		if x.a.Passe() != x.veut {
			t.Errorf("cas %d : %+v", i, x.a)
		}
	}
	if s := titreAttaque(i18n.FR, 3, 12); s != "3 adresses passées, 12 arrêtées" {
		t.Error(s)
	}
	if s := titreAttaque(i18n.EN, 1, 0); s != "1 address got through" {
		t.Error(s)
	}
}

// Grand écran : réservé aux administrateurs, une seule page pour les deux
// sources, sans le nom essayé par l'inconnu.
func TestAttaquesDirect(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Attaques = attaques.Nouveau(b.h.maintenant)
	if code, _, _ := b.get(b.client(), cheminAttaquesDirect+"/stream"); code == http.StatusOK {
		t.Fatal("flux sans connexion")
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.geoEssai(t)
	m := b.blocagesEssai(t, "203.0.113.1")
	b.executer(t, `INSERT INTO console_echecs(jour, ip, n, derniere) VALUES (?, '91.9.0.90', 9, 0)`, debutJour(b.h.maintenant()))
	b.c.noterEchec("203.0.113.90", "mot2passe-tapé-au-mauvais-endroit", "essai")
	code, corps, h := b.get(cl, cheminAttaquesDirect)
	if code != http.StatusOK || !strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatal(code, h)
	}
	pageContient(t, corps, []string{`data-theme="sombre"`, "attaques-direct.js", `data-ad-case="flux"`, `data-ad-case="mirador"`}, []string{`data-ad-case="cs"`, `data-ad-case="mail"`, " style="})

	resp, err := cl.Get(b.srv.URL + cheminAttaquesDirect + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lu := bufio.NewReader(resp.Body)
	lire := func(veut string, v any) string {
		t.Helper()
		var nom string
		for {
			l, err := lu.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if x, ok := strings.CutPrefix(l, "event: "); ok {
				nom = strings.TrimSpace(x)
			}
			if x, ok := strings.CutPrefix(l, "data: "); ok {
				if nom != veut {
					t.Fatalf("%s au lieu de %s : %s", nom, veut, x)
				}
				if err := json.Unmarshal([]byte(x), v); err != nil {
					t.Fatal(err)
				}
				return x
			}
		}
	}
	var l []ligneAttaque
	if brut := lire("avant", &l); len(l) != 2 || strings.Contains(brut, "mot2passe") {
		t.Fatalf("premières lignes : %s", brut)
	}
	// Les ronds : 91.9.0.90 a essayé un mot de passe (Allemagne).
	var fond fondCarte
	if brut := lire("fond", &fond); fond.Pays["DE"] != "passe" || len(fond.Monde) != 0 || len(fond.Europe) != 1 || fond.Europe[0].Texte != "1" || strings.Contains(brut, "91.9.") {
		t.Errorf("ronds : %s", brut)
	}
	var c struct {
		C map[string]compteurDirect `json:"c"`
	}
	if lire("chiffres", &c); c.C["mirador"].Total != "1" || c.C["flux"].Total != "1" || c.C["mirador"].Barres[29] != 100 {
		t.Errorf("chiffres : %+v", c)
	}
	m.Recevoir("fw", protocole.FluxBloque{IP: netip.MustParseAddr("203.0.113.2"), Proto: "tcp", Port: 23, N: 4}, b.h.maintenant())
	b.c.opt.Attaques.Noter(attaques.Evenement{Genre: attaques.CrowdSec, IP: "203.0.113.3", Lieu: "<b>", Detail: "crowdsecurity/ssh-bf", Banni: true, Le: b.h.maintenant()})
	brut := lire("lignes", &l)
	if len(l) != 2 || strings.Contains(brut, "<b>") {
		t.Fatalf("nouvelles lignes : %s", brut)
	}
	for _, x := range l {
		switch x.IP {
		case "203.0.113.2":
			if x.Passe || x.N != 4 || x.Quoi != "Arrêtée · tcp/23 (Telnet)" && !strings.HasPrefix(x.Quoi, "Arrêtée") {
				t.Errorf("blocage : %+v", x)
			}
		case "203.0.113.3":
			if !x.Passe || !strings.HasPrefix(x.Quoi, "Bannie par CrowdSec · ") {
				t.Errorf("CrowdSec : %+v", x)
			}
		default:
			t.Errorf("ligne en trop : %+v", x)
		}
	}
}

func TestCompteurDirect(t *testing.T) {
	var m [60]int
	m[0], m[1], m[59] = 1, 1, 1000
	x := compteurDe(i18n.FR, m)
	if x.Barres[0] != 4 || x.Barres[1] != 0 || x.Barres[29] != 100 || strings.ReplaceAll(x.Total, "\u202f", " ") != "1 002" && !strings.HasPrefix(x.Total, "1") {
		t.Errorf("%+v", x)
	}
}

// Les noms tirés d'une table ne sont pas vus par TestClesTraduites.
func TestNomsAttaquesTraduits(t *testing.T) {
	for _, m := range []map[string]string{nomsAttaques, nomsTuiles} {
		for cle, x := range m {
			if x != "SSH" && x != "CrowdSec" && x != "mirador" && i18n.T(i18n.EN, x) == x {
				t.Errorf("%s : %q sans traduction", cle, x)
			}
		}
	}
}

// BenchmarkAttaquesDepuis : le pire cas, 7 jours d'heures pleines de 1 000
// adresses toutes différentes (limite du magasin des flux bloqués).
func BenchmarkAttaquesDepuis(b *testing.B) {
	db, err := base.Ouvrir(filepath.Join(b.TempDir(), "flux.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	m, err := fluxbloques.Nouveau(b.Context(), fluxbloques.Options{DB: db})
	if err != nil {
		b.Fatal(err)
	}
	t := time.Now()
	for h := range 168 {
		if _, err := db.Exec(`WITH RECURSIVE k(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM k WHERE i < 999)
			INSERT INTO heures(heure, genre, a, b, n) SELECT ?1, 'i', '45.' || ?2 || '.' || (i / 250) || '.' || (i % 250), '', 1 + i % 50 FROM k`,
			t.Add(-time.Duration(h)*time.Hour).Unix()/3600*3600, h); err != nil {
			b.Fatal(err)
		}
	}
	c := &Console{db: db, opt: Options{Flux: &fluxbloques.Flux{Entrants: m}}, journal: slog.New(slog.DiscardHandler)}
	for _, semaine := range []bool{false, true} {
		b.Run(fmt.Sprintf("semaine=%v", semaine), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if x := c.attaquesDepuis(b.Context(), "", debutAttaques(semaine, t), t); x.Arretees < 20000 {
					b.Fatal(x.Arretees)
				}
			}
		})
	}
}

// Comparaison des jours, au plus gros : 48 000 lignes SSH sur 7 jours.
func BenchmarkEvolution(b *testing.B) {
	db, err := base.Ouvrir(filepath.Join(b.TempDir(), "flux.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	ssh, err := fluxbloques.NouveauxEchecsSSH(b.Context(), db, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	t := time.Now()
	if _, err := db.Exec(`WITH RECURSIVE k(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM k WHERE i < 47999)
		INSERT INTO ssh_echecs(jour, ip, machine, n) SELECT ?1 - (i % 7) * 86400, '45.1.' || (i / 250) || '.' || (i % 250), 'web1', 3 FROM k`, debutJour(t)); err != nil {
		b.Fatal(err)
	}
	c := &Console{db: db, opt: Options{Flux: &fluxbloques.Flux{SSH: ssh}}, journal: slog.New(slog.DiscardHandler)}
	b.Run("jours", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			c.evolutionAttaques(b.Context(), "", t)
		}
	})
	b.Run("rapport", func(b *testing.B) { // chaque heure : aujourd'hui et hier (SPEC § 516)
		b.ReportAllocs()
		r := rapportMois{Mois: t.UTC().Format("2006-01")}
		c.attaquesRapport(b.Context(), &r, t)
		for b.Loop() {
			c.attaquesRapport(b.Context(), &r, t)
		}
	})
}
