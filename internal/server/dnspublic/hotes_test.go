// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestRepartir(t *testing.T) {
	r := repartir([]string{"example.org", "mail.example.org", "example.net"},
		Noms{Sondes: []string{"cloud.example.org", "imap.mail.example.org", "www.example.net", "ailleurs.example", "example.org"},
			Certificats: []string{"*.example.org", "vieux.example.org", "Cloud.example.org."}})
	dit := func(d string) string {
		var l []string
		for _, x := range r[d] {
			if x.sur {
				l = append(l, x.nom+"!")
			} else {
				l = append(l, x.nom)
			}
		}
		return strings.Join(l, " ")
	}
	for d, voulu := range map[string]string{"example.org": "example.org! www.example.org cloud.example.org! imap.mail.example.org! vieux.example.org",
		"mail.example.org": "mail.example.org!", "example.net": "example.net! www.example.net!"} {
		if x := dit(d); x != voulu {
			t.Errorf("%s : %s\nvoulu %s", d, x, voulu)
		}
	}
}

func TestAdressesSites(t *testing.T) {
	const d = "example.org"
	f := &fauxDNS{noms: map[string][]string{d: {"203.0.113.7", "2001:db8::7"}, "cloud." + d: {"203.0.113.7", "2001:db8::7"}, "nas." + d: {"192.168.1.5"}}}
	alias := map[string]string{}
	s := &Suivi{DNS: f, Alias: func(_ context.Context, n string) (string, bool, error) {
		return alias[n], alias[n] == "parti.example", nil
	}}
	noms := repartir([]string{d}, Noms{Sondes: []string{"cloud." + d, "nas." + d}, Certificats: []string{"vieux." + d, "aide." + d}})[d]
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	var r Domaine
	jour := func(n int, voulu string) {
		t.Helper()
		b, _ := json.Marshal(r) // écrit puis relu, comme en vrai
		var avant Domaine
		if err := json.Unmarshal(b, &avant); err != nil {
			t.Fatal(err)
		}
		h, c, _ := s.hotes(t.Context(), noms, avant, false, t0.AddDate(0, 0, n))
		r = Domaine{Hotes: h, Changements: borner(append(avant.Changements, c...))}
		var l []string
		for _, x := range c {
			l = append(l, strings.Join(x.Hotes, "+")+" "+x.Avant+" > "+x.Apres)
		}
		if x := strings.Join(l, "\n"); x != voulu {
			t.Errorf("jour %d : %s\nvoulu %s", n, x, voulu)
		}
	}
	alias["aide."+d] = "parti.example"
	jour(0, "")
	if h := r.Hotes; len(h) != 4 || !h["nas."+d].Interne || !h["aide."+d].Perdu || slices.Contains(h["cloud."+d].Adresses, "192.168.1.5") {
		t.Errorf("%+v", h)
	}
	f.noms[d] = []string{"203.0.113.99"} // même réseau : le même hébergeur
	f.noms["cloud."+d] = []string{"panne"}
	jour(1, "")
	if len(r.Hotes["cloud."+d].Adresses) != 2 {
		t.Error("panne : l'adresse d'avant est gardée")
	}
	f.noms["cloud."+d], f.noms[d] = []string{"203.0.113.99"}, []string{"203.0.113.99"}
	jour(2, "")
	f.noms["cloud."+d], f.noms[d] = []string{"198.51.100.1"}, []string{"198.51.100.1"}
	jour(3, "example.org+cloud.example.org 203.0.113.99 > 198.51.100.1")
	personne := func(string) bool { return false }
	if x := r.Detournes(personne); len(x) != 1 || len(x[0].Hotes) != 2 {
		t.Errorf("à regarder : %+v", x)
	}
	if x := r.Detournes(func(a string) bool { return a == "198.51.100.1" }); len(x) != 0 {
		t.Errorf("site déplacé sur une de vos machines : %+v", x)
	}
	f.noms["cloud."+d] = []string{"203.0.113.99"} // remis : rien de neuf, et plus à regarder
	jour(4, "")
	if x := r.Detournes(personne); len(x) != 1 || !slices.Equal(x[0].Hotes, []string{d}) {
		t.Errorf("remis : %+v", x)
	}
	delete(f.noms, d)
	jour(5, "example.org 198.51.100.1 > ")
	if x := r.Detournes(personne); len(x) != 0 {
		t.Errorf("site retiré : %+v", x)
	}
	if (Changement{Quoi: QuoiAdresse, Avant: "203.0.113.1", Apres: "198.51.100.1, 203.0.113.1"}).Remplace() {
		t.Error("une adresse de plus n'est pas un détournement")
	}
}

func TestBorner(t *testing.T) {
	l := []Changement{{Quoi: "NS"}}
	for range 20 {
		l = append(l, Changement{Quoi: QuoiAdresse})
	}
	if l = borner(l); len(l) != maxChangesAdresse+1 || l[0].Quoi != "NS" {
		t.Errorf("%+v", l)
	}
}

// DNS en panne pour ce domaine : aucune question de plus, rien de perdu.
func TestHotesPanne(t *testing.T) {
	f := &fauxDNS{jamais: true}
	s := &Suivi{DNS: f}
	t0 := time.Now()
	avant := Domaine{Hotes: map[string]Hote{"example.org": {Adresses: []string{"203.0.113.7"}, Vu: t0.Unix()}}}
	h, c, _ := s.hotes(t.Context(), []nomHote{{"example.org", true}, {"www.example.org", false}}, avant, true, t0)
	if f.n != 0 || len(c) != 0 || len(h) != 1 {
		t.Errorf("%d questions, %+v %+v", f.n, c, h)
	}
	var noms []nomHote
	for i := range 60 {
		noms = append(noms, nomHote{string(rune('a'+i%26)) + strings.Repeat("x", i) + ".example.org", true})
	}
	f.jamais = false
	if h, _, reste := s.hotes(t.Context(), noms, Domaine{}, false, t0); len(h) != maxHotes || reste != 20 {
		t.Errorf("%d noms, %d de trop", len(h), reste)
	}
}

// Vrai échange DNS, sur la machine : la suite des alias, et un nom perdu.
func TestAlias(t *testing.T) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go func() {
		b := make([]byte, 1500)
		for {
			n, a, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			var q dnsmessage.Message
			if q.Unpack(b[:n]) != nil {
				continue
			}
			q.Response = true
			vers := func(de, a string) dnsmessage.Resource {
				return dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(de), Class: dnsmessage.ClassINET},
					Body: &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName(a)}}
			}
			switch nom := q.Questions[0].Name.String(); nom {
			case "blog.example.org.":
				q.RCode = dnsmessage.RCodeNameError
				q.Answers = []dnsmessage.Resource{vers(nom, "X.pages.example."), vers("X.pages.example.", "y.pages.example.")}
			case "cloud.example.org.":
				q.Answers = []dnsmessage.Resource{vers(nom, "vps.example.net."), {Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("vps.example.net."), Class: dnsmessage.ClassINET},
					Body: &dnsmessage.AResource{A: [4]byte{203, 0, 113, 7}}}}
			case "rien.example.org.":
				q.RCode = dnsmessage.RCodeNameError
			case "panne.example.org.":
				q.RCode = dnsmessage.RCodeServerFailure
			}
			if p, err := q.Pack(); err == nil {
				_, _ = c.WriteTo(p, a)
			}
		}
	}()
	for nom, voulu := range map[string]struct {
		cible string
		perdu bool
		err   bool
	}{"blog": {"x.pages.example", true, false}, "cloud": {"vps.example.net", false, false}, "rien": {}, "panne": {"", false, true}} {
		cible, perdu, err := demanderAlias(t.Context(), &net.Dialer{}, c.LocalAddr().String(), nom+".example.org")
		if cible != voulu.cible || perdu != voulu.perdu || (err != nil) != voulu.err {
			t.Errorf("%s : %q %v %v", nom, cible, perdu, err)
		}
	}
}
