// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Direct du trafic web (SPEC § 219, lot 2) : capture d'une seconde.

func requeteTest(site, chemin, ip, ua string, code int, duree float64) *Requete {
	return &Requete{Hote: site, Methode: "GET", Chemin: chemin, Code: code, Envoye: 1000, Duree: duree, IP: ip, Logiciel: ua}
}

func TestCaptureDirect(t *testing.T) {
	l := &Lecteur{}
	if w := l.ReleverDirect(true); w != nil {
		t.Fatal("première seconde : rien à envoyer (incomplète)")
	}
	if !l.direct.actif.Load() {
		t.Fatal("capture non démarrée")
	}
	o := &Options{}
	now := time.Unix(1_700_000_000, 0)
	for i := 0; i < 5; i++ {
		l.direct.ajouter(requeteTest("a.example.org", "/api/users/"+strconv.Itoa(1000+i), "192.0.2.10", "Mozilla/5.0 Firefox/120.0", 200, 0.03), "nginx", o, now)
	}
	l.direct.ajouter(requeteTest("a.example.org", "/.env", "198.51.100.7", "zgrab/0.x", 404, 0.001), "nginx", o, now)
	l.direct.ajouter(requeteTest("b.example.org", "/", "198.51.100.7", "curl/8.0", 502, -1), "nginx", o, now)
	w := l.ReleverDirect(true)
	if w == nil || w.Vues != 7 || len(w.Lignes) != 7 {
		t.Fatalf("relevé : %+v", w)
	}
	if len(w.Sites) != 2 || w.Sites[0].Site != "a.example.org" || w.Sites[0].Classes[0] != 5 || w.Sites[0].Classes[2] != 1 {
		t.Fatalf("sites : %+v", w.Sites)
	}
	// Durée 0,03 s : 4e seau (≤ 0,05) ; 0,001 : 1er ; inconnue : pas comptée.
	if w.Sites[0].Seaux[2] != 5 || w.Sites[0].Seaux[0] != 1 || w.Sites[1].Seaux != [protocole.DirectWebNbSeaux]int{} {
		t.Fatalf("seaux : %+v", w.Sites)
	}
	if w.Chemins[0].Nom != "/api/users/…" || w.Chemins[0].N != 5 {
		t.Fatalf("identifiants regroupés : %+v", w.Chemins)
	}
	if w.Clients[0].Nom != "192.0.2.10" || w.Clients[1].Nom != "198.51.100.7" || w.Clients[1].E4xx != 1 {
		t.Fatalf("clients : %+v", w.Clients)
	}
	if err := w.Valider(); err != nil {
		t.Fatal(err)
	}
	// Seconde suivante : tout a été vidé.
	if w := l.ReleverDirect(true); w.Vues != 0 || len(w.Sites) != 0 || len(w.Lignes) != 0 {
		t.Fatalf("pas vidé : %+v", w)
	}
	// Arrêt : la mémoire est rendue, plus rien n'est capté.
	if w := l.ReleverDirect(false); w != nil || l.direct.actif.Load() || l.direct.sites != nil {
		t.Fatal("capture non arrêtée")
	}
}

func TestCaptureDirectSansDetail(t *testing.T) {
	l := &Lecteur{opt: Options{SansDetail: true}}
	l.ReleverDirect(true)
	l.direct.ajouter(requeteTest("a.example.org", "/secret/chemin", "192.0.2.10", "curl/8.0", 200, 0.1), "nginx", &l.opt, time.Now())
	w := l.ReleverDirect(true)
	if !w.SansDetail || w.Vues != 1 || len(w.Chemins)+len(w.Clients)+len(w.Lignes) != 0 || len(w.Logiciels) != 1 {
		t.Fatalf("sans détail : %+v", w)
	}
	l = &Lecteur{opt: Options{Adresses: AdressesAucune}}
	l.ReleverDirect(true)
	l.direct.ajouter(requeteTest("a.example.org", "/", "192.0.2.10", "curl/8.0", 200, 0.1), "nginx", &l.opt, time.Now())
	w = l.ReleverDirect(true)
	if !w.SansAdresses || len(w.Clients) != 0 || w.Lignes[0].Client != "" || len(w.Chemins) != 1 {
		t.Fatalf("sans adresses : %+v", w)
	}
}

// Réservoir : au-delà de 50 lignes, un échantillon de 50 ; plus de 20
// sites : le reste dans « autres », les totaux restent justes.
func TestCaptureDirectBornes(t *testing.T) {
	l := &Lecteur{}
	l.ReleverDirect(true)
	now := time.Now()
	for i := 0; i < 1000; i++ {
		l.direct.ajouter(requeteTest("s"+strconv.Itoa(i%30)+".example.org", "/", "192.0.2.1", "curl/8.0", 200, 0.1), "nginx", &l.opt, now)
	}
	w := l.ReleverDirect(true)
	if w.Vues != 1000 || len(w.Lignes) != protocole.DirectWebLignes {
		t.Fatalf("vues %d, lignes %d", w.Vues, len(w.Lignes))
	}
	if len(w.Sites) != protocole.DirectWebSites || w.Sites[len(w.Sites)-1].Site != SiteAutres {
		t.Fatalf("sites : %d, dernier %q", len(w.Sites), w.Sites[len(w.Sites)-1].Site)
	}
	total := 0
	for _, s := range w.Sites {
		total += s.Classes[0]
	}
	if total != 1000 {
		t.Fatalf("total des sites %d, attendu 1000", total)
	}
	if err := w.Valider(); err != nil {
		t.Fatal(err)
	}
}

func TestCheminDirect(t *testing.T) {
	masquer := func(s string) string { return strings.ReplaceAll(s, "motdepasse", "***") }
	for _, c := range []struct{ entree, attendu string }{
		{"", ""},
		{"-", ""},
		{"/", "/"},
		{"/api/v1/users/42?token=abc", "/api/v1/users/…"},
		{"/doc/550e8400-e29b-41d4-a716-446655440000/edit", "/doc/…/edit"},
		{"/s/aZ3kP9qL0mN2xY7w", "/s/…"},
		{"/static/app.0123456789abcdef.js", "/static/app.0123456789abcdef.js"},
		{"/reset/motdepasse", "/reset/***"},
		{"/a#ancre", "/a"},
	} {
		if r := cheminDirect(c.entree, masquer); r != c.attendu {
			t.Errorf("cheminDirect(%q) = %q, attendu %q", c.entree, r, c.attendu)
		}
	}
	long := "/" + strings.Repeat("é", 500)
	if r := cheminDirect(long, nil); len([]rune(r)) != protocole.DirectWebChemin || !strings.HasSuffix(r, "…") {
		t.Errorf("chemin long : %d caractères", len([]rune(r)))
	}
}

func TestAdresseClient(t *testing.T) {
	for _, c := range []struct{ ip, mode, attendu string }{
		{"192.0.2.10", AdressesEntieres, "192.0.2.10"},
		{"192.0.2.10", AdressesMasquees, "192.0.2.x"},
		{"::ffff:192.0.2.10", AdressesMasquees, "192.0.2.x"},
		{"2001:db8:1:2::5", AdressesMasquees, "2001:db8:1::/48"},
		{"[2001:db8::1]", AdressesEntieres, "2001:db8::1"},
		{"192.0.2.10", AdressesAucune, ""},
		{"-", AdressesEntieres, ""},
		{"<script>", AdressesEntieres, ""},
	} {
		if r := adresseClient(c.ip, c.mode); r != c.attendu {
			t.Errorf("adresseClient(%q, %q) = %q, attendu %q", c.ip, c.mode, r, c.attendu)
		}
	}
}

func TestFamilleLogiciel(t *testing.T) {
	for _, c := range []struct{ ua, attendu string }{
		{"", "-"},
		{"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "robot Googlebot"},
		{"curl/8.4.0", "curl"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:121.0) Gecko/20100101 Firefox/121.0", "Firefox"},
		{"Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36", "Chrome mobile"},
		{"Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Version/17.1 Safari/605.1.15", "Safari"},
		{"Mozilla/5.0 Edg/120.0", "Edge"},
		{"SomeCrawler/1.0", "robot"},
		{"MonOutil/2.0 (x)", "MonOutil"},
		{"<>\"'", "autre"},
	} {
		if r := familleLogiciel(c.ua); r != c.attendu {
			t.Errorf("familleLogiciel(%q) = %q, attendu %q", c.ua, r, c.attendu)
		}
	}
}

// Coût d'une requête lue pendant le direct (mesure du lot 2).
func BenchmarkCaptureDirect(b *testing.B) {
	l := &Lecteur{}
	l.ReleverDirect(true)
	now := time.Now()
	r := requeteTest("a.example.org", "/api/v1/users/42", "192.0.2.10", "Mozilla/5.0 (X11; Linux x86_64) Gecko/20100101 Firefox/121.0", 200, 0.03)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		l.direct.ajouter(r, "nginx", &l.opt, now)
		if i%1000 == 999 {
			l.ReleverDirect(true)
		}
	}
}

// Pire cas d'un relevé (20 sites, classements pleins, 50 lignes aux
// chemins de 200 caractères) : sous la taille acceptée par le serveur.
func TestTailleDirectWebPireCas(t *testing.T) {
	l := &Lecteur{}
	l.ReleverDirect(true)
	now := time.Now()
	for i := 0; i < 5000; i++ {
		n := strconv.Itoa(i)
		// Chemin sans chiffre (sinon remplacé par « … » : plus court).
		lettres := strings.Map(func(r rune) rune { return r - '0' + 'a' }, n)
		r := requeteTest("site-"+strconv.Itoa(i%40)+"-tres-long-nom.exemple-de-domaine.example.org", "/"+strings.Repeat("dossier/", 30)+lettres,
			"2001:db8:"+strconv.FormatInt(int64(i), 16)+"::"+n, "Outil"+n+"/1.0", 200+i%400, 0.1)
		l.direct.ajouter(r, "nginx", &l.opt, now)
	}
	w := l.ReleverDirect(true)
	d := protocole.Direct{T: 1, Reseau: true, Web: w}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("relevé web, pire cas : %d octets (limite %d)", len(b), protocole.TailleMaxDirectWeb)
	if len(b) > protocole.TailleMaxDirectWeb {
		t.Fatalf("relevé trop gros : %d octets", len(b))
	}
}

// Page Requêtes (SPEC § 219.16) : le filtre du serveur choisit les lignes
// (à partir de la seconde suivante), 200 au plus ; les compteurs comptent
// toujours tout.
func TestCaptureDirectFiltre(t *testing.T) {
	l := &Lecteur{}
	l.ReleverDirect(true)
	now := time.Now()
	l.direct.ajouter(requeteTest("a.example.org", "/", "192.0.2.1", "curl/8.0", 200, 0.1), "nginx", &l.opt, now)
	f := &protocole.FiltreDirect{Code: "err", Client: "198.51.100."}
	l.FiltrerDirect(f)
	f.Code = "2xx" // copie gardée par le lecteur : sans effet
	// Seconde en cours : encore sans filtre (une seconde ne mélange pas deux filtres).
	l.direct.ajouter(requeteTest("a.example.org", "/", "192.0.2.1", "curl/8.0", 200, 0.1), "nginx", &l.opt, now)
	if w := l.ReleverDirect(true); w.Requetes || len(w.Lignes) != 2 {
		t.Fatalf("seconde sans filtre : %+v", w)
	}
	for i := 0; i < 1000; i++ {
		ip, code := "192.0.2.1", 200
		if i%2 == 0 {
			ip, code = "198.51.100."+strconv.Itoa(i%250), 404
		}
		if i%10 == 0 {
			code = 200 // client du filtre, mais pas une erreur
		}
		l.direct.ajouter(requeteTest("a.example.org", "/x", ip, "curl/8.0", code, 0.1), "nginx", &l.opt, now)
	}
	w := l.ReleverDirect(true)
	if !w.Requetes || w.Filtre != "client=198.51.100.&codes=err" || w.Vues != 1000 || w.Retenues != 400 || len(w.Lignes) != protocole.DirectRequetesLignes {
		t.Fatalf("filtré : requetes %v, filtre %q, vues %d, retenues %d, lignes %d", w.Requetes, w.Filtre, w.Vues, w.Retenues, len(w.Lignes))
	}
	for _, x := range w.Lignes {
		if x.Code != 404 || !strings.HasPrefix(x.Client, "198.51.100.") {
			t.Fatalf("ligne hors filtre : %+v", x)
		}
	}
	if w.Sites[0].Classes[0] != 600 || w.Sites[0].Classes[2] != 400 {
		t.Errorf("compteurs : %+v", w.Sites[0].Classes)
	}
	if err := w.Valider(); err != nil {
		t.Fatal(err)
	}
	// Filtre vide : toutes les lignes (200 au plus), mode requetes gardé.
	l.FiltrerDirect(&protocole.FiltreDirect{})
	l.ReleverDirect(true)
	for i := 0; i < 120; i++ {
		l.direct.ajouter(requeteTest("a.example.org", "/", "192.0.2.1", "curl/8.0", 200, 0.1), "nginx", &l.opt, now)
	}
	if w := l.ReleverDirect(true); !w.Requetes || w.Filtre != "" || w.Retenues != 120 || len(w.Lignes) != 120 {
		t.Fatalf("filtre vide : %+v", w)
	}
	// Plus de page Requêtes : 50 lignes au hasard, comme avant.
	l.FiltrerDirect(nil)
	l.ReleverDirect(true)
	for i := 0; i < 120; i++ {
		l.direct.ajouter(requeteTest("a.example.org", "/", "192.0.2.1", "curl/8.0", 200, 0.1), "nginx", &l.opt, now)
	}
	if w := l.ReleverDirect(true); w.Requetes || len(w.Lignes) != protocole.DirectWebLignes {
		t.Fatalf("sans filtre : %+v", w)
	}
}

// Taille du relevé de la page Requêtes au pire cas (200 lignes aux
// chemins de 200 caractères, adresses IPv6 entières).
func TestTailleReleveRequetes(t *testing.T) {
	l := &Lecteur{}
	l.FiltrerDirect(&protocole.FiltreDirect{})
	l.ReleverDirect(true)
	now := time.Now()
	for i := 0; i < 2000; i++ {
		s := strconv.Itoa(i)
		l.direct.ajouter(requeteTest("site"+strconv.Itoa(i%30)+".example.org", "/"+strings.Repeat("dossier"+s+"/", 30), "2001:db8:1234:5678:9abc:def0:1234:"+strconv.FormatInt(int64(i), 16),
			"Mozilla/5.0 Firefox/120.0", 200+i%300, 0.123456), "nginx", &l.opt, now)
	}
	w := l.ReleverDirect(true)
	b, err := json.Marshal(protocole.Direct{T: now.UnixMilli(), Web: w})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("relevé page Requêtes, pire cas : %d octets, %d lignes (limite %d)", len(b), len(w.Lignes), protocole.TailleMaxDirectRequetes)
	if len(w.Lignes) != protocole.DirectRequetesLignes || len(b) > protocole.TailleMaxDirectRequetes {
		t.Errorf("trop gros : %d octets", len(b))
	}
}

// Coût par requête lue avec un filtre (page Requêtes ouverte).
func BenchmarkCaptureDirectFiltre(b *testing.B) {
	l := &Lecteur{}
	l.FiltrerDirect(&protocole.FiltreDirect{Code: "err", Chemin: "/wp"})
	l.ReleverDirect(true)
	l.ReleverDirect(true)
	r := requeteTest("a.example.org", "/wp-login.php", "198.51.100.7", "Mozilla/5.0 Firefox/120.0", 404, 0.01)
	now := time.Now()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		l.direct.ajouter(r, "nginx", &l.opt, now)
		if i%5000 == 4999 {
			l.ReleverDirect(true)
		}
	}
}
