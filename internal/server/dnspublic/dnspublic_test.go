// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

// fauxDNS : nom → valeurs ; « panne » : pas de réponse.
type fauxDNS struct {
	mu     sync.Mutex
	noms   map[string][]string
	n      int
	jamais bool
}

func (f *fauxDNS) lire(nom string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	if !strings.HasSuffix(nom, ".") {
		return nil, errors.New("nom incomplet : " + nom)
	}
	l := f.noms[strings.TrimSuffix(nom, ".")]
	if len(l) == 1 && l[0] == "panne" || f.jamais {
		return nil, &net.DNSError{IsTimeout: true}
	}
	if len(l) == 0 {
		return nil, &net.DNSError{IsNotFound: true}
	}
	return l, nil
}
func (f *fauxDNS) LookupHost(_ context.Context, n string) ([]string, error) { return f.lire(n) }
func (f *fauxDNS) LookupTXT(_ context.Context, n string) ([]string, error) {
	if !strings.HasSuffix(n, ".") {
		return nil, errors.New("nom incomplet")
	}
	return f.lire("txt:" + n)
}
func (f *fauxDNS) LookupMX(_ context.Context, n string) (out []*net.MX, err error) {
	l, err := f.lire("mx:" + n)
	for _, x := range l {
		out = append(out, &net.MX{Host: x})
	}
	return out, err
}

func (f *fauxDNS) LookupSRV(_ context.Context, service, proto, n string) (_ string, out []*net.SRV, err error) {
	l, err := f.lire("srv:_" + service + "._" + proto + "." + n)
	for _, x := range l {
		out = append(out, &net.SRV{Target: x, Port: 443})
	}
	return "", out, err
}

func (f *fauxDNS) LookupNS(_ context.Context, n string) (out []*net.NS, err error) {
	l, err := f.lire("ns:" + n)
	for _, x := range l {
		out = append(out, &net.NS{Host: x})
	}
	return out, err
}

func TestListesNoires(t *testing.T) {
	f := &fauxDNS{noms: map[string][]string{}}
	for _, l := range ListesNoires { // en service
		f.noms["2.0.0.127."+l.Zone] = []string{"127.0.0.2"}
	}
	s := &Suivi{DNS: f}
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	voir := func(avant map[string]Adresse) string {
		m, muettes := s.listesNoires(t.Context(), []string{"203.0.113.7", "2001:db8::1"}, avant, t0)
		var l []string
		for _, a := range []string{"203.0.113.7", "2001:db8::1"} {
			for _, p := range m[a].Listes {
				l = append(l, strings.TrimSpace(a+" "+p.Nom+" "+p.Sens))
			}
		}
		return strings.Join(l, "\n") + "|" + strings.Join(muettes, ",")
	}
	verifier := func(quoi, got, voulu string) {
		t.Helper()
		if got != voulu {
			t.Errorf("%s : %s\nvoulu %s", quoi, got, voulu)
		}
	}
	verifier("propre", voir(nil), "|")
	const zen = "7.113.0.203.zen.spamhaus.org"
	f.noms[zen] = []string{"127.0.0.10", "127.0.0.11"}
	verifier("adresse de box", voir(nil), "|")
	f.noms[zen] = []string{"127.0.0.2", "127.0.0.4", "127.0.0.10"}
	f.noms["7.113.0.203.bl.spamcop.net"] = []string{"127.0.0.2"}
	f.noms["1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.zen.spamhaus.org"] = []string{"127.0.0.3"}
	verifier("listée", voir(nil), "203.0.113.7 SpamCop\n203.0.113.7 Spamhaus machine piratée ou infectée\n2001:db8::1 Spamhaus envoi de spam|")
	// Liste qui dit oui à tout, ou qui refuse nos questions : ignorée, et le
	// résultat d'avant est gardé.
	f.noms["1.0.0.127.bl.spamcop.net"] = []string{"127.0.0.2"}
	f.noms["2.0.0.127.zen.spamhaus.org"] = []string{"127.255.255.254"}
	f.noms["2.0.0.127.psbl.surriel.com"] = []string{"panne"}
	dit := func(jours int) map[string]Adresse {
		return map[string]Adresse{"203.0.113.7": {Listes: []Presence{{Nom: "SpamCop", Vu: t0.AddDate(0, 0, -jours).Unix()}}}}
	}
	verifier("muettes", voir(dit(2)), "203.0.113.7 SpamCop|PSBL,SpamCop,Spamhaus")
	verifier("muettes depuis longtemps", voir(dit(8)), "|PSBL,SpamCop,Spamhaus")
	f.noms["2.0.0.127.dnsbl.dronebl.org"] = []string{"198.51.100.1"} // DNS menteur
	verifier("menteur", voir(nil), "|DroneBL,PSBL,SpamCop,Spamhaus")
}

func TestDomaine(t *testing.T) {
	const d = "example.org"
	f := &fauxDNS{}
	s := &Suivi{DNS: f}
	dix := "v=spf1"
	inclus := map[string][]string{}
	for i := range 11 {
		dix += fmt.Sprintf(" include:s%d.example.net", i)
		inclus[fmt.Sprintf("txt:s%d.example.net", i)] = []string{"v=spf1 -all"}
	}
	inclus["txt:"+d] = []string{dix + " -all"}
	for nom, x := range map[string]struct {
		dns              map[string][]string
		cle              Cle
		spf, dkim, dmarc string // état, puis début du texte
		sous             bool
	}{
		"rien": {map[string][]string{"mx:" + d: {"mail.example.org."}}, Cle{}, "attention absent", " aucune clé", "attention absent", false},
		"tout bon": {map[string][]string{"txt:" + d: {"autre=1", "v=spf1 mx -all"}, "txt:_dmarc." + d: {"v=DMARC1; p=reject; rua=mailto:a@example.org"},
			"txt:dkim._domainkey." + d: {"v=DKIM1; k=rsa; p=MIIB abc"}}, Cle{"dkim", "MIIBabc"}, "ok en place", "ok clé publiée, la même", "ok les faux mails sont refusés", false},
		"autre clé": {map[string][]string{"txt:" + d: {"v=spf1 +all"}, "txt:_dmarc." + d: {"v=DMARC1;p=none"}, "txt:dkim._domainkey." + d: {"v=DKIM1;p=AUTRE"}},
			Cle{"dkim", "MIIBabc"}, "erreur autorise tout Internet", "erreur la clé du DNS", "attention surveille seulement", false},
		"clé absente, sélecteur courant ailleurs": {map[string][]string{"txt:" + d: {"v=spf1 a mx"}, "txt:_dmarc." + d: {"v=DMARC1; p=quarantine"}},
			Cle{"dkim", "MIIBabc"}, "attention incomplet", "attention clé du serveur de messagerie absente", "ok les faux mails vont", false},
		"redirigé": {map[string][]string{"txt:" + d: {"v=spf1 redirect=_spf.example.net"}, "txt:_spf.example.net": {"v=spf1 ip4:192.0.2.0/24 ?all"}, "txt:s1._domainkey." + d: {"k=rsa; p=abc"}},
			Cle{}, "attention ne demande rien", "ok clé publiée", "attention absent", false},
		"trop de recherches":    {inclus, Cle{}, "attention plus de 10", " pas de messagerie", "attention absent", false},
		"règle incluse absente": {map[string][]string{"txt:" + d: {"v=spf1 include:absent.example.net ~all"}}, Cle{}, "attention une règle incluse", " pas de messagerie", "attention absent", false},
		"redirigé avec macro":   {map[string][]string{"txt:" + d: {"v=spf1 redirect=%{d}.example.net"}}, Cle{}, " dépend de", " pas de messagerie", "attention absent", false},
		"MX muet":               {map[string][]string{"mx:" + d: {"panne"}, "txt:" + d: {"v=spf1 -all"}}, Cle{}, "ok en place", " pas de réponse", "attention absent", false},
		"boucle":                {map[string][]string{"txt:" + d: {"v=spf1 include:" + d + " -all"}}, Cle{}, "attention plus de 10", " pas de messagerie", "attention absent", false},
		"deux SPF":              {map[string][]string{"txt:" + d: {"v=spf1 -all", "v=spf1 mx -all"}}, Cle{}, "attention écrit deux fois", " pas de messagerie", "attention absent", false},
		"panne":                 {map[string][]string{"txt:" + d: {"v=spf1 include:x.example.net -all"}, "txt:x.example.net": {"panne"}, "txt:_dmarc." + d: {"panne"}, "txt:mail._domainkey." + d: {"panne"}}, Cle{}, " pas de réponse", " pas de réponse", " pas de réponse", false},
		"sous-domaine":          {map[string][]string{"txt:_dmarc." + d: {"v=DMARC1; p=reject; sp=none"}}, Cle{}, "attention absent", " pas de messagerie", "attention surveille", true},
	} {
		f.noms = x.dns
		quoi := d
		if x.sous {
			quoi = "sous." + d
		}
		r := s.domaine(t.Context(), quoi, x.cle, Domaine{}, time.Now())
		for _, y := range []struct {
			n string
			p Point
			v string
		}{{"SPF", r.SPF, x.spf}, {"DKIM", r.DKIM, x.dkim}, {"DMARC", r.DMARC, x.dmarc}} {
			if got := y.p.Etat + " " + y.p.Texte; !strings.HasPrefix(got, y.v) {
				t.Errorf("%s, %s : %q, voulu %q", nom, y.n, got, y.v)
			}
		}
	}
	g, l := Domaine{SPF: Point{Etat: Attention}, DKIM: Point{Etat: Erreur}, DMARC: Point{Etat: OK}}.Faibles(nil)
	if g != Erreur || strings.Join(l, ",") != "SPF,DKIM" {
		t.Error(g, l)
	}
}

func TestTour(t *testing.T) {
	ctx, dossier := t.Context(), t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dossier, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, filepath.Join(dossier, "copies")); err != nil {
		t.Fatal(err)
	}
	f := &fauxDNS{noms: map[string][]string{}}
	var adresses []string
	mail := map[string]Cle{}
	s := &Suivi{DB: db, Journal: slog.New(slog.DiscardHandler), DNS: f, Adresses: func(context.Context) ([]string, error) { return adresses, nil },
		Messagerie: func(context.Context) map[string]Cle { return mail }}
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	tour := func(dt time.Duration, force, demande bool) Resultats {
		t.Helper()
		f.n = 0
		if err := s.Tour(ctx, t0.Add(dt), force); err != nil {
			t.Fatal(err)
		}
		if (f.n > 0) != demande {
			t.Errorf("à %s : %d questions", dt, f.n)
		}
		r, err := Lire(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	tour(0, true, false) // rien de réglé
	mail["example.org"] = Cle{}
	if r := tour(time.Minute, false, true); len(r.Domaines) != 1 {
		t.Errorf("%+v", r)
	}
	tour(time.Hour, false, false)
	tour(time.Hour, true, true)
	tour(time.Hour+30*time.Second, true, false)
	adresses = []string{"203.0.113.7"}
	if r := tour(2*time.Hour, false, true); len(r.Adresses) != 1 {
		t.Errorf("%+v", r)
	}
	tour(27*time.Hour, false, true)
	// Panne du DNS : le point grave reste, la question est reposée une heure
	// après, et la réponse d'avant ne compte plus au bout d'une semaine.
	f.noms["txt:example.org"] = []string{"v=spf1 +all"}
	tour(54*time.Hour, false, true)
	f.jamais = true
	for _, x := range []struct {
		h     int
		grave bool
	}{{79, true}, {81, true}, {54 + 7*24 + 1, false}} {
		if r := tour(time.Duration(x.h)*time.Hour, false, true); (r.Domaines["example.org"].SPF.Etat == Erreur) != x.grave || !r.Incomplet {
			t.Errorf("panne, heure %d : %+v", x.h, r)
		}
	}
	adresses, mail = nil, nil
	if r := tour(300*time.Hour, false, false); len(r.Domaines)+len(r.Adresses) != 0 {
		t.Errorf("retiré : %+v", r)
	}
}

func TestValider(t *testing.T) {
	l, err := Valider([]string{"Example.org", "@example.org", "xn--caf-dma.fr", "café.fr."})
	if err != nil || strings.Join(l, " ") != "example.org xn--caf-dma.fr" {
		t.Errorf("%v %v", l, err)
	}
	for _, x := range []string{"local", "nas.lan", "192.0.2.1", "a b.fr", "co.uk", "https://example.org"} {
		if _, err := Valider([]string{x}); err == nil {
			t.Errorf("%q accepté", x)
		}
	}
}
