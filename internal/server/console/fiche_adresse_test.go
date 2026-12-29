// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/fluxbloques"
)

// Chaque flux « en direct » de la console est connu des agents : sa durée n'est
// pas un temps de réponse (SPEC § 542).
func TestFluxConsole(t *testing.T) {
	fichiers, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var tout strings.Builder
	for _, f := range fichiers {
		if b, err := os.ReadFile(f); err != nil { // #nosec G304 -- fichiers du paquet
			t.Fatal(err)
		} else if !strings.HasSuffix(f, "_test.go") {
			tout.Write(b)
		}
	}
	src := tout.String()
	fonctions := regexp.MustCompile(`(?m)^func \(c \*Console\) (\w+)\(q \*req`)
	n := 0
	for _, p := range fonctions.FindAllStringSubmatchIndex(src, -1) {
		nom, corps := src[p[2]:p[3]], src[p[0]:]
		corps, _, _ = strings.Cut(corps, "\n}\n")
		if !strings.Contains(corps, `"text/event-stream`) && !strings.Contains(corps, "ouvrirFluxTW(q)") {
			continue
		}
		route := regexp.MustCompile(`"GET ([^" ]*)"(?: *\+ *(\w+))?, .*c\.` + nom + `\)`).FindStringSubmatch(src)
		if route == nil {
			t.Errorf("%s : route introuvable", nom)
			continue
		}
		chemin := route[1]
		if route[2] != "" {
			c := regexp.MustCompile(`(?:const )?\b` + route[2] + ` *= "([^"]+)"`).FindStringSubmatch(src)
			if c == nil {
				t.Errorf("%s : chemin %s introuvable", nom, route[2])
				continue
			}
			chemin += c[1]
		}
		if n++; !protocole.FluxConsole(strings.ReplaceAll(chemin, "{nom}", "web1")) {
			t.Errorf("%s : %s absent de protocole.FluxConsole", nom, chemin)
		}
	}
	if n < 9 {
		t.Errorf("%d flux trouvés", n)
	}
	for _, x := range []string{"/machines//live", "/machines/a/b/live", "/changes/x", "/cybersecurity/live", "/logs/live", "/"} {
		if protocole.FluxConsole(x) {
			t.Errorf("%s pris pour un flux", x)
		}
	}
}

// La fiche d'une adresse, ouverte par un chiffre : même période, même nombre,
// et ce qui a été bloqué (SPEC § 543).
func TestFicheAdresse(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	horloge := m
	f, err := fluxbloques.Nouveau(t.Context(), fluxbloques.Options{DB: b.db, Detail: true, Maintenant: func() time.Time { return horloge }})
	if err != nil {
		t.Fatal(err)
	}
	bloquer := func(il time.Duration, pf, regle string, port, n int) {
		horloge = m.Add(-il)
		f.Recevoir(pf, protocole.FluxBloque{IP: netip.MustParseAddr("203.0.113.77"), Proto: "tcp", Port: port, N: n, Regle: regle}, horloge)
		horloge = horloge.Add(time.Hour)
		f.Ecrire(t.Context(), false)
	}
	bloquer(5*24*time.Hour, "fw", "règle 81", 3389, 40)
	bloquer(3*time.Hour, "fw", "règle <b>7", 22, 12)
	bloquer(2*time.Hour, "vps", "DROP_IN:", 443, 5)
	// Ping et GRE : pas de port, le protocole est écrit (SPEC § 547).
	horloge = m
	for proto, ip := range map[string]string{"icmp": "203.0.113.78", "gre": "203.0.113.79"} {
		f.Recevoir("proxy", protocole.FluxBloque{IP: netip.MustParseAddr(ip), Proto: proto, N: 9}, m)
	}
	f.Ecrire(t.Context(), true)
	horloge = m
	so, err := fluxbloques.Nouveau(t.Context(), fluxbloques.Options{Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	b.c.opt.Flux = fluxbloques.NouveauFlux(f, so)
	r := blocageDefaut()
	r.Actif = true
	if err := b.c.ecrireBlocage(t.Context(), r, "admin", "essai", "", m); err != nil {
		t.Fatal(err)
	}
	page := func(adresse string) string {
		code, x, _ := b.get(c, adresse)
		if code != http.StatusOK {
			t.Fatalf("%s : %d\n%s", adresse, code, x)
		}
		return x
	}
	pageContient(t, page("/address?ip=203.0.113.77&periode=hier"),
		[]string{`id="pare-feu"`, "Bloquée par les pare-feu, depuis hier <small class=\"doux\">17</small>", "<code>tcp/22</code>", "règle &lt;b&gt;7", "DROP_IN:", "Depuis hier", "Depuis hier : 17 blocages (2 pare-feu)"},
		[]string{"tcp/3389", "<b>7"})
	pageContient(t, page("/address?ip=203.0.113.77"), []string{"7 jours <small class=\"doux\">57</small>", "tcp/3389"}, nil)
	pageContient(t, page("/address?ip=203.0.113.77&periode=3"), []string{"3 jours <small class=\"doux\">17</small>"}, nil)
	pageContient(t, page("/address?ip=203.0.113.77&periode=<x>"), []string{"57</small>"}, []string{"<x>"})
	pageContient(t, page("/address?ip=203.0.113.78"), []string{"<code>ICMP</code>"}, []string{"pas notés"})
	pageContient(t, page("/address?ip=203.0.113.79"), []string{"<code>GRE</code>"}, nil)
	// Le tableau mène à la fiche, avec le même nombre.
	pageContient(t, page("/cybersecurity?vue=adresses"), []string{`href="/address?ip=203.0.113.77&amp;periode=hier#pare-feu"`, ">17</a>"}, []string{"#ssh"})
	pageContient(t, page("/cybersecurity?vue=adresses&periode=7j"), []string{`periode=7j#pare-feu"`, ">57</a>"}, nil)
	pageContient(t, page("/blocked-flows?periode=24h"), []string{`href="/address?ip=203.0.113.77&amp;periode=1#pare-feu"`}, nil)
}

// « Masquer » une ligne de « À regarder » (SPEC § 542).
func TestMasquerTraficWeb(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	envoyer := func(action, genre, site, retour string) string {
		_, _, h := b.post(c, "/web-traffic/hide", url.Values{"csrf": {b.csrf(c, "/web-traffic")}, "action": {action}, "genre": {genre}, "machine": {"web1"}, "site": {site}, "serveur": {"nginx"}, "retour": {retour}})
		return h.Get("Location")
	}
	if l := envoyer("masquer", "muet", "vieux.exemple.fr", "/web-traffic?periode=24h"); l != "/web-traffic?periode=24h#a-regarder" {
		t.Errorf("retour %q", l)
	}
	if l := envoyer("masquer", "lent", "lent.exemple.fr", "https://ailleurs.exemple"); strings.Contains(l, "ailleurs") {
		t.Errorf("retour %q", l)
	}
	envoyer("masquer", "lent", "lent.exemple.fr", "/web-traffic") // deux fois : une seule ligne
	envoyer("masquer", "inconnu", "x", "/web-traffic")
	envoyer("masquer", "lent", strings.Repeat("x", 301), "/web-traffic")
	l := b.c.lireMasquesTW(t.Context())
	if len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	muet, lent := regarderTW{Genre: "muet", Machine: "web1", Nom: "vieux.exemple.fr", Serveur: "nginx"}, regarderTW{Genre: "lent", Machine: "web1", Nom: "lent.exemple.fr", Serveur: "nginx"}
	autre := muet
	autre.Machine = "web2"
	if masqueDeTW(l, muet, m) == nil || masqueDeTW(l, muet, m.Add(15*24*time.Hour)) != nil || masqueDeTW(l, lent, m.Add(400*24*time.Hour)) == nil || masqueDeTW(l, autre, m) != nil {
		t.Error("durée ou ligne d'un masque")
	}
	envoyer("remettre", "lent", "lent.exemple.fr", "/web-traffic")
	if l = b.c.lireMasquesTW(t.Context()); len(l) != 1 || l[0].Genre != "muet" {
		t.Errorf("%+v", l)
	}
}

// Messagerie : la fiche dit quelles boîtes l'adresse a essayées ; un chiffre de
// « Boîtes les plus visées » dit qui essaie (SPEC § 543).
func TestFicheAdresseMessagerie(t *testing.T) {
	b, c, _, _ := bancBoites(t)
	b.echecMail(t, time.Hour, "<b>alice@example.org", "203.0.113.20", 3)
	b.echecMail(t, 5*time.Hour, "bob@example.org", "203.0.113.20", 2)
	b.echecMail(t, 5*24*time.Hour, "bob@example.org", "203.0.113.20", 4)
	b.echecMail(t, time.Hour, "bob@example.org", "203.0.113.21", 1)
	_, x, _ := b.get(c, "/address?ip=203.0.113.20&periode=hier")
	pageContient(t, x, []string{`id="mail"`, "Messagerie, depuis hier", `Mots de passe refusés <small class="doux">5</small>`, "bob@", "&lt;b&gt;alice@"}, []string{"<b>alice", "Rien d'autre"})
	_, x, _ = b.get(c, "/address?ip=203.0.113.20")
	pageContient(t, x, []string{`Mots de passe refusés <small class="doux">9</small>`}, nil)
	_, x, _ = b.get(c, "/mail?vue=protection")
	pageContient(t, x, []string{`href="/address?ip=203.0.113.20#mail"`, "visee=bob%40example.org#visee"}, []string{`id="visee"`})
	_, x, _ = b.get(c, "/mail?vue=protection&visee=bob%40example.org")
	_, x, _ = strings.Cut(x, `id="visee"`)
	x, _, _ = strings.Cut(x, "</section>")
	pageContient(t, x, []string{"bob@example.org", ">6</a>", "203.0.113.21"}, nil)
}
