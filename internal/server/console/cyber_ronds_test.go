// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/geoip"
)

// geoEssai : 81.x en France, 91.x en Allemagne, 101.x à Singapour, 111.x en
// Chine ; un réseau connu, 91.1.
func (b *banc) geoEssai(t *testing.T) {
	t.Helper()
	ecrire := func(nom, texte string) string {
		var z bytes.Buffer
		zw := gzip.NewWriter(&z)
		_, _ = zw.Write([]byte(texte))
		_ = zw.Close()
		d := t.TempDir()
		if err := os.WriteFile(filepath.Join(d, nom), z.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return d
	}
	var pays strings.Builder
	for _, x := range []struct {
		a    int
		pays string
	}{{81, "FR"}, {91, "DE"}, {101, "SG"}, {111, "CN"}} {
		for i := range 256 { // la base exige au moins 1 000 plages
			fmt.Fprintf(&pays, "%d.%d.0.0,%d.%d.255.255,%s\n", x.a, i, x.a, i, x.pays)
		}
	}
	j := slog.New(slog.DiscardHandler)
	b.c.opt.GeoIP = &geoip.Base{Dossier: ecrire("dbip-country-lite.csv.gz", pays.String()), Journal: j}
	b.c.opt.Reseaux = &geoip.Base{Dossier: ecrire("dbip-asn-lite.csv.gz", "91.1.0.0,91.1.255.255,64510,\"Exemple <Cloud>\"\n"), Journal: j, Reseaux: true}
	l := blocageDefaut()
	l.Actif = true
	if err := b.c.ecrireBlocage(t.Context(), l, "test", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
}

// Carte des attaques (SPEC § 515) : les deux côtés du pare-feu, la période, le
// détail d'un pays et ce qui change.
func TestCarteAttaquesPays(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.geoEssai(t)
	auj := b.h.maintenant()
	m, err := fluxbloques.Nouveau(t.Context(), fluxbloques.Options{DB: b.db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	for pf, ips := range map[string][]string{"fw": {"91.9.0.1", "91.9.0.2", "111.0.0.1"}, "vps": {"91.9.0.1"}} {
		for _, ip := range ips {
			m.Recevoir(pf, protocole.FluxBloque{IP: netip.MustParseAddr(ip), Proto: "tcp", Port: 22, N: 1}, auj)
		}
	}
	m.Ecrire(t.Context(), true)
	ssh, err := fluxbloques.NouveauxEchecsSSH(t.Context(), b.db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	b.c.opt.Flux = &fluxbloques.Flux{Entrants: m, SSH: ssh}
	noter := func(jours int, ip, machine string) {
		t.Helper()
		if _, err := b.db.Exec(`INSERT INTO ssh_echecs(jour, ip, machine, n) VALUES (?, ?, ?, 3)`, debutJour(auj)-int64(jours)*86400, ip, machine); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 { // Allemagne : 4 hier, 1 avant-hier
		noter(1, fmt.Sprint("91.1.0.", i+1), "web1")
	}
	noter(1, "91.1.0.1", "web2") // même adresse, autre machine : comptée une fois
	noter(2, "91.1.0.9", "web1")
	noter(1, "101.0.0.1", "web1") // Singapour : nouveau
	noter(4, "81.0.0.1", "web1")  // France : seulement sur 7 jours
	page := func(suite string) string {
		t.Helper()
		code, corps, _ := b.get(cl, "/cybersecurity?vue=adresses"+suite)
		if code != 200 {
			t.Fatal(suite, code)
		}
		return corps
	}
	puces := func(corps string) string {
		_, x, _ := strings.Cut(corps, `<ul class="ca-pays">`)
		x, _, _ = strings.Cut(x, "</ul>")
		return x
	}

	corps := page("")
	pageContient(t, corps, []string{"<b>5</b><span>", "<b>3</b><span>", "Hier : 4 de plus qu&#39;avant-hier", "Zoom sur l&#39;Europe", `href="#cap-DE"`,
		"Singapour : 1 adresse passée"}, []string{`id="pays"`, `href="#cap-CN"`, "Aucune adresse insistante"})
	pageContient(t, puces(corps), []string{"Allemagne <b>4</b>", "nouveau", "Singapour <b>1</b>", "en hausse</span> 3"}, []string{"France", "Chine"})

	// Un pays : réseaux et machines visées, chaque adresse une fois par machine.
	corps = page("&pays=DE")
	pageContient(t, corps, []string{`id="pays"`, "Exemple &lt;Cloud&gt;</dt><dd>4</dd>", "web1</dt><dd>4</dd>", "web2</dt><dd>1</dd>", "Passées</dt><dd>4</dd>", "Arrêtées</dt><dd>2</dd>",
		"Hier : 3 de plus qu&#39;avant-hier", "Ce qui est visé", "Tous les pays"}, []string{"Arrêtées par</h4>", "Exemple <Cloud>"})

	// L'autre côté du pare-feu.
	corps = page("&cote=arretees&par=ssh")
	pageContient(t, corps, []string{"ca-bleue", "Retirer ce filtre", "91.9.0.1", "111.0.0.1"}, []string{"Mots de passe", "Hier :", "nouveau</span>"})
	pageContient(t, puces(corps), []string{"Allemagne <b>2</b>", "Chine <b>1</b>"}, []string{"Singapour"})
	_, tableau, _ := strings.Cut(corps, `id="adresses"`)
	pageContient(t, tableau, nil, []string{"91.1.0.1<"})
	corps = page("&cote=arretees&pays=DE")
	pageContient(t, corps, []string{"Arrêtées par</h4>", "fw</dt><dd>2</dd>", "vps</dt><dd>1</dd>"}, []string{"web1</dt>"})

	// 7 jours : la France apparaît, rien n'est comparé.
	corps = page("&periode=7j")
	pageContient(t, corps, []string{"<b>7</b><span>", "Adresses les plus insistantes, 7 jours", "periode=7j"}, []string{"Hier :", "nouveau</span>"})
	pageContient(t, puces(corps), []string{"France <b>1</b>", "Allemagne <b>5</b>"}, nil)

	// Un genre choisi : la cible des autres genres n'est pas mêlée.
	e := &cyber.Evenements{DB: b.c.db, Journal: b.c.journal}
	e.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: "site9", Adresse: "91.1.0.1", Detail: "sql · x/ · 404", N: 2, Dernier: auj})
	e.Ecrire(t.Context(), auj)
	pageContient(t, page("&pays=DE&par=web"), []string{"site9</dt><dd>1</dd>"}, []string{"web1</dt>", "Arrêtées</dt>"})
	pageContient(t, page("&pays=ZZ&cote=%3Cb%3E&periode=%3Cb%3E"), nil, []string{`id="pays"`, "<b><b>"})
}

// mirador vient d'arriver : tout serait « nouveau », donc rien n'est comparé.
func TestEvolutionTropTot(t *testing.T) {
	b := nouveauBanc(t)
	auj := b.h.maintenant()
	poser := func(jours int) {
		if _, err := b.db.Exec(`INSERT INTO console_echecs(jour, ip, n, derniere) VALUES (?, '203.0.113.9', 9, 0)`, debutJour(auj)-int64(jours)*86400); err != nil {
			t.Fatal(err)
		}
	}
	poser(1)
	poser(2)
	if e := b.c.evolutionAttaques(t.Context(), "", auj); e != nil {
		t.Errorf("comparé : %+v", e)
	}
	poser(5)
	if e := b.c.evolutionAttaques(t.Context(), "", auj); e == nil || e.Total.Hier != 1 || e.Total.Avant != 1 || e.Pays[""].Nouveau {
		t.Errorf("%+v", e)
	}
}

func TestEcartPays(t *testing.T) {
	for _, x := range []struct{ hier, avant, veut int }{{5, 3, 0}, {6, 3, 3}, {103, 100, 0}, {130, 100, 30}, {2, 9, 0}} {
		if h := (ecartPays{Hier: x.hier, Avant: x.avant}).Hausse(); h != x.veut {
			t.Errorf("%+v : %d", x, h)
		}
	}
	for e, veut := range map[ecartPays]string{{Hier: 4, Avant: 1}: "Yesterday: 3 more than the day before", {Hier: 1, Avant: 4}: "Yesterday: 3 fewer than the day before", {Hier: 2, Avant: 2}: "Yesterday: same as the day before"} {
		if s := texteEcart(i18n.EN, e); s != veut {
			t.Error(s)
		}
	}
}

// Chaque pays a son rond : dans le dessin, pas sur un autre s'il y a la place,
// et le plus gros nombre a le plus gros rond.
func TestRondsAttaques(t *testing.T) {
	for code := range nomsPetitsPays {
		if _, ok := centresPays[code]; !ok {
			t.Errorf("%s : pas de place sur la carte", code)
		}
	}
	vide := func(code string, n int, r *rondCarte) { r.Lien = code }
	maison := centresPays["FR"]
	monde, europe := rondsAttaques(i18n.FR, map[string]int{"CA": 59, "FR": 18, "DE": 13, "US": 9, "RU": 8, "VN": 6, "SG": 3, "BE": 2, "NL": 2, "XX": 5, "BR": 0}, maison, vide)
	if len(monde) != 6 || len(europe) != 4 || monde[0].Lien != "CA" || monde[1].Lien != "" || monde[1].Texte != "35" || europe[0].Lien != "FR" {
		t.Fatalf("%+v\n%+v", monde, europe)
	}
	verifier := func(l []rondCarte, ech float64) {
		for i, a := range l {
			for _, b := range l[i+1:] {
				if h := math.Hypot(a.X-b.X, a.Y-b.Y); h < a.R+b.R-.5 {
					t.Errorf("%s sur %s : %.1f", a.Lien, b.Lien, h)
				}
				if a.R < b.R {
					t.Errorf("%s plus petit que %s", a.Lien, b.Lien)
				}
			}
			if ech != 1 && math.Hypot(a.X-maison[0], a.Y-maison[1]) < a.R+1 {
				t.Errorf("%s cache vos serveurs", a.Lien)
			}
		}
	}
	verifier(monde, 1)
	verifier(europe, echelleEurope)

	// Tous les pays à la fois : bornés, sans NaN, et les mêmes à chaque appel.
	tous := map[string]int{}
	for code := range centresPays {
		tous[code] = 1000 + len(tous)*7%50
	}
	debut := time.Now()
	monde, europe = rondsAttaques(i18n.FR, tous, maison, vide)
	if d := time.Since(debut); d > time.Second {
		t.Errorf("trop long : %v", d)
	}
	if len(monde)+len(europe) != len(tous)+1 {
		t.Errorf("%d + %d ronds pour %d pays", len(monde), len(europe), len(tous))
	}
	for _, r := range append(monde, europe...) {
		if !(r.X > -20 && r.X < 1020 && r.Y > 20 && r.Y < 540 && r.R > 0) {
			t.Errorf("rond hors de la carte : %+v", r)
		}
	}
	m2, _ := rondsAttaques(i18n.FR, tous, maison, vide)
	if !slices.Equal(monde, m2) {
		t.Error("la carte change d'un appel à l'autre")
	}
	for _, code := range []string{"FR", "DE", "PT", "FI", "GR", "MT", "UA"} {
		if p, _ := centreRond(code); !dansEurope(p) || code != "MT" && !slices.Contains(paysDuZoom, code) {
			t.Errorf("%s hors du zoom", code)
		}
	}
	for _, code := range []string{"RU", "TR", "MA", "EG", "GL"} {
		if p, _ := centreRond(code); dansEurope(p) {
			t.Errorf("%s dans le zoom", code)
		}
	}
}

// Une source trop bavarde ou illisible : rien n'est comparé plutôt que faux.
func TestEvolutionIncomplete(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.db.Exec(`WITH RECURSIVE k(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM k WHERE i < ?1)
		INSERT INTO console_echecs(jour, ip, n, derniere) SELECT ?2, '45.' || (i / 65536) || '.' || (i / 256 % 256) || '.' || (i % 256), 9, 0 FROM k`, vuesLues, debutJour(b.h.maintenant())-4*86400); err != nil {
		t.Fatal(err)
	}
	if e := b.c.evolutionAttaques(t.Context(), "", b.h.maintenant()); e != nil {
		t.Error("comparé malgré une lecture coupée")
	}
}

// Rien vu, GéoIP pas là : la carte s'affiche quand même, sans rond ni détail.
func TestCarteAttaquesVide(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	for _, u := range []string{"", "&periode=7j&cote=arretees", "&pays=FR&par=ssh"} {
		code, corps, _ := b.get(cl, "/cybersecurity?vue=adresses"+u)
		if code != 200 {
			t.Fatal(u, code)
		}
		pageContient(t, corps, []string{"viennent les attaques", "Carte vide", "Vos serveurs"}, []string{"ca-zoom", "ca-rond", `id="pays"`, "Hier :"})
	}
}
