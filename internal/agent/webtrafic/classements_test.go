// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Classements horaires (SPEC § 219, lot 3).

// horloge : heure réglable des tests.
type horloge struct{ t time.Time }

func (h *horloge) maintenant() time.Time { return h.t }

func classementsTest(debut time.Time) (*Classements, *horloge) {
	h := &horloge{t: debut}
	c := NouveauxClassements()
	c.maintenant = h.maintenant
	return c, h
}

func TestListeSpaceSaving(t *testing.T) {
	l := listeSS{cap: 3, m: map[string]*entreeSS{}}
	// « a » très fréquent, mélangé à 100 noms vus une fois : jamais perdu.
	for i := 0; i < 100; i++ {
		l.ajouter("a", 0)
		l.ajouter("n"+strconv.Itoa(i), 1)
	}
	if len(l.m) != 3 || len(l.tas) != 3 {
		t.Fatalf("capacité dépassée : %d", len(l.m))
	}
	for i, x := range l.tas {
		if x.i != i || l.m[x.nom] != x || (i > 0 && l.tas[(i-1)/2].n > x.n) {
			t.Fatalf("tas faux en %d : %+v", i, x)
		}
	}
	p := l.premiers(2)
	if len(p) != 2 || p[0].Nom != "a" || p[0].N != 100 || p[0].E4xx != 0 {
		t.Fatalf("premiers : %+v", p)
	}
	// Surestimation bornée : 4xx jamais au-dessus du compte.
	for _, x := range l.premiers(3) {
		if x.E4xx > x.N {
			t.Errorf("4xx > N : %+v", x)
		}
	}
}

func TestClassementsHeure(t *testing.T) {
	debut := time.Unix(1_765_000_800, 0) // heure ronde
	c, h := classementsTest(debut.Add(10 * time.Minute))
	o := &Options{}
	for i := 0; i < 30; i++ {
		c.Ajouter(requeteTest("a.example.org", "/api/users/"+strconv.Itoa(1000+i), "192.0.2.10", "Mozilla/5.0 Firefox/120.0", 200, 0.03), "a.example.org", "nginx", o)
	}
	for i := 0; i < 5; i++ {
		c.Ajouter(requeteTest("a.example.org", "/.env", "198.51.100.7", "zgrab/0.x", 404, 0.001), "a.example.org", "nginx", o)
	}
	c.Ajouter(requeteTest("b.example.org", "/", "2001:db8:1:2::5", "curl/8.0", 502, -1), "b.example.org", "nginx", o)
	if f := c.Finies(false); len(f) != 0 {
		t.Fatalf("heure pas finie, déjà en file : %+v", f)
	}
	// Heure suivante : l'heure finie part dans la file.
	h.t = debut.Add(time.Hour + time.Minute)
	f := c.Finies(false)
	if len(f) != 1 || f[0].Heure != debut.Unix() || len(f[0].Sites) != 2 {
		t.Fatalf("file : %+v", f)
	}
	if err := f[0].Valider(); err != nil {
		t.Fatal(err)
	}
	a := f[0].Sites[0]
	if a.Site != "a.example.org" || a.Serveur != "nginx" || a.Requetes != 35 {
		t.Fatalf("site le plus actif d'abord : %+v", a)
	}
	if a.Chemins[0].Nom != "/api/users/…" || a.Chemins[0].N != 30 || a.Chemins[1].Nom != "/.env" || a.Chemins[1].E4xx != 5 {
		t.Fatalf("chemins : %+v", a.Chemins)
	}
	if a.Clients[0].Nom != "192.0.2.10" || a.Clients[1].E4xx != 5 {
		t.Fatalf("clients : %+v", a.Clients)
	}
	if a.Codes[0].Nom != "200" || a.Codes[1].Nom != "404" || a.Logiciels[0].N != 30 {
		t.Fatalf("codes, logiciels : %+v %+v", a.Codes, a.Logiciels)
	}
	// Reçue : oubliée.
	c.Recues(1)
	if f := c.Finies(false); len(f) != 0 {
		t.Fatalf("pas oubliée : %+v", f)
	}
}

func TestClassementsAdresses(t *testing.T) {
	debut := time.Unix(1_765_000_800, 0)
	for _, x := range []struct {
		mode, attendu string
		pays          bool
	}{
		{AdressesEntieres, "192.0.2.10", false},
		{AdressesMasquees, "192.0.2.x", false},
		// Non gardées : bloc envoyé pour le pays seulement.
		{AdressesAucune, "192.0.2.x", true},
	} {
		c, h := classementsTest(debut)
		c.Ajouter(requeteTest("a.example.org", "/", "192.0.2.10", "curl/8.0", 200, 0.01), "a.example.org", "nginx", &Options{Adresses: x.mode})
		h.t = debut.Add(time.Hour)
		f := c.Finies(x.pays)
		if len(f) != 1 || f[0].Sites[0].Clients[0].Nom != x.attendu || f[0].Sites[0].PaysSeulement != x.pays {
			t.Errorf("%q : %+v", x.mode, f)
		}
	}
}

// Plus de 10 sites : plusieurs envois ; file bornée.
func TestClassementsDecoupeEtFile(t *testing.T) {
	debut := time.Unix(1_765_000_800, 0)
	c, h := classementsTest(debut)
	o := &Options{}
	for i := 0; i < 25; i++ {
		site := "s" + strconv.Itoa(i) + ".example.org"
		for j := 0; j <= i; j++ {
			c.Ajouter(requeteTest(site, "/", "192.0.2.1", "curl/8.0", 200, 0.01), site, "nginx", o)
		}
	}
	h.t = debut.Add(time.Hour)
	f := c.Finies(false)
	if len(f) != 3 || len(f[0].Sites) != 10 || len(f[2].Sites) != 5 || f[0].Sites[0].Site != "s24.example.org" {
		t.Fatalf("découpe : %d envois", len(f))
	}
	for _, e := range f {
		if e.Heure != debut.Unix() {
			t.Errorf("heure : %d", e.Heure)
		}
	}
	// 200 heures sans envoi : la file garde les plus récentes.
	for k := 2; k < 200; k++ {
		c.Ajouter(requeteTest("a", "/", "192.0.2.1", "curl/8.0", 200, 0.01), "a", "nginx", o)
		h.t = debut.Add(time.Duration(k) * time.Hour)
	}
	f = c.Finies(false)
	if len(f) != maxFinies || f[len(f)-1].Heure != debut.Add(198*time.Hour).Unix() {
		t.Fatalf("file : %d, dernière %d", len(f), f[len(f)-1].Heure)
	}
}

// Détail coupé : rien n'est rangé ni envoyé.
func TestLecteurSansDetailPasDeClassement(t *testing.T) {
	l := Nouveau(Options{SansDetail: true})
	l.cls.maintenant = func() time.Time { return time.Unix(1_765_000_800, 0) }
	if f := l.HeuresFinies(); f != nil {
		t.Fatalf("détail coupé : %+v", f)
	}
}

func TestScan4xx(t *testing.T) {
	debut := time.Unix(1_765_000_800, 0)
	c, h := classementsTest(debut)
	for m := 0; m < 3; m++ {
		h.t = debut.Add(time.Duration(m) * time.Minute)
		for i := 0; i < 100; i++ {
			c.Noter4xx("203.0.113.9")
		}
		c.Noter4xx("192.0.2.1")
	}
	lot := func(mode string) string {
		var b metrics.Batch
		c.CollecterScan(&b, mode)
		return texteLot(&b)
	}
	if s := lot(AdressesEntieres); !strings.Contains(s, "mirador_web_4xx_adresse_max{adresse=203.0.113.9,} 300") {
		t.Fatalf("entières : %s", s)
	}
	if s := lot(AdressesMasquees); !strings.Contains(s, "adresse=203.0.113.x,} 300") {
		t.Fatalf("masquées : %s", s)
	}
	if s := lot(AdressesAucune); !strings.Contains(s, "adresse=-,} 300") {
		t.Fatalf("non gardées : %s", s)
	}
	// 5 minutes plus tard : les vieilles minutes ne comptent plus.
	h.t = debut.Add(7 * time.Minute)
	if s := lot(AdressesEntieres); !strings.Contains(s, "mirador_web_4xx_adresse_max{adresse=,} 0") {
		t.Fatalf("après 5 min : %s", s)
	}
}

// BenchmarkClassementsAjouter : coût par requête (pire cas : chemins et
// clients tous différents, listes pleines).
func BenchmarkClassementsAjouter(b *testing.B) {
	c := NouveauxClassements()
	t0 := time.Unix(1_765_000_800, 0)
	c.maintenant = func() time.Time { return t0 }
	o := &Options{}
	rs := make([]*Requete, 4096)
	for i := range rs {
		rs[i] = requeteTest("a.example.org", "/page"+strconv.Itoa(i)+"/x", "192.0.2."+strconv.Itoa(i%250)+"", "Mozilla/5.0 Firefox/120.0", 200+(i%3)*100, 0.01)
		rs[i].IP = "10." + strconv.Itoa(i/250) + "." + strconv.Itoa(i%250) + ".1"
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		c.Ajouter(rs[i%len(rs)], "a.example.org", "nginx", o)
		i++
	}
}

// BenchmarkClassementsCourant : trafic ordinaire (50 chemins, 200
// adresses, quelques logiciels qui reviennent).
func BenchmarkClassementsCourant(b *testing.B) {
	c := NouveauxClassements()
	t0 := time.Unix(1_765_000_800, 0)
	c.maintenant = func() time.Time { return t0 }
	o := &Options{}
	rs := make([]*Requete, 1000)
	uas := []string{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0 Safari/537.36",
		"Mozilla/5.0 (X11; Linux x86_64; rv:120.0) Gecko/20100101 Firefox/120.0", "curl/8.0", "Googlebot/2.1"}
	for i := range rs {
		rs[i] = requeteTest("a.example.org", "/page"+strconv.Itoa(i%50), "192.0.2."+strconv.Itoa(i%200), uas[i%len(uas)], 200, 0.01)
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		c.Ajouter(rs[i%len(rs)], "a.example.org", "nginx", o)
		i++
	}
}

// BenchmarkClassementsMemoire : mémoire au pire cas : 50 sites aux listes
// pleines pendant l'heure, et la file d'attente pleine (serveur
// injoignable).
func BenchmarkClassementsMemoire(b *testing.B) {
	for b.Loop() {
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		c := NouveauxClassements()
		t0 := time.Unix(1_765_000_800, 0)
		h := t0
		c.maintenant = func() time.Time { return h }
		o := &Options{}
		remplir := func() {
			for s := 0; s < 50; s++ {
				site := "site" + strconv.Itoa(s) + ".example.org"
				for i := 0; i < 300; i++ {
					r := requeteTest(site, "/rubrique/article-"+strconv.Itoa(i)+"-un-titre-assez-long", "198.51.100."+strconv.Itoa(i%250), "Logiciel/"+strconv.Itoa(i%60), 200+i%30, 0.01)
					r.IP = "2001:db8:" + strconv.Itoa(s) + "::" + strconv.Itoa(i)
					c.Ajouter(r, site, "nginx", o)
				}
			}
		}
		for k := 0; k < 30; k++ { // 30 heures sans envoi
			remplir()
			h = h.Add(time.Hour)
		}
		remplir()
		runtime.GC()
		runtime.ReadMemStats(&m1)
		b.ReportMetric(float64(m1.HeapAlloc-m0.HeapAlloc)/(1<<20), "Mio")
		b.ReportMetric(float64(len(c.finies)), "envois_en_file")
		runtime.KeepAlive(c)
	}
}
