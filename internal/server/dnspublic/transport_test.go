// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"mirador-stack/internal/adresses"
)

type fauxWeb func(*http.Request) (int, string)

func (f fauxWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	code, corps := f(r)
	if code == 0 {
		return nil, errors.New("injoignable")
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(corps)), Request: r}, nil
}

func TestLivraison(t *testing.T) {
	const d = "example.org"
	f := &fauxDNS{noms: map[string][]string{"mx:" + d + ".": nil}}
	politique, code := "", 200
	dns := map[string][][]byte{}
	s := &Suivi{DNS: f, HTTP: &http.Client{Transport: fauxWeb(func(r *http.Request) (int, string) {
		if r.URL.String() != "https://mta-sts.example.org/.well-known/mta-sts.txt" {
			return 0, ""
		}
		return code, politique
	})}, Question: func(_ context.Context, nom string, g dnsmessage.Type) ([][]byte, error) {
		l := dns[g.String()+" "+nom]
		if len(l) == 1 && l[0] == nil {
			return nil, errors.New("panne")
		}
		return l, nil
	}}
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	sts, rpt := "txt:_mta-sts."+d, "txt:_smtp._tls."+d
	base := map[string][]string{"mx:" + d: {"mail.example.org."}}
	const ds, tlsa = "43 ", "52 _25._tcp.mail.example.org"
	for _, x := range []struct {
		nom, politique string
		code           int
		txt            map[string][]string
		dns            map[string][][]byte
		quoi, etat     string
		texte          string
	}{
		{nom: "rien", quoi: "MTA-STS", texte: "absent (facultatif)"},
		{nom: "rien", quoi: "TLS-RPT", texte: "absent (facultatif)"},
		{nom: "rien", quoi: "DANE", texte: "absent (facultatif)"},
		{nom: "rien", quoi: "DNSSEC", texte: "absent (facultatif)"},
		{nom: "obligatoire", quoi: "MTA-STS", code: 200, politique: "version: STSv1\r\nmode: enforce\r\nmx: mail.example.org\r\nmax_age: 604800\r\n", txt: map[string][]string{sts: {"v=STSv1; id=1"}}, etat: OK, texte: "chiffrement obligatoire"},
		{nom: "étoile", quoi: "MTA-STS", code: 200, politique: "version: STSv1\nmax_age: 9\nmode: testing\nmx: *.example.org\n", txt: map[string][]string{sts: {"v=STSv1; id=1"}}, etat: OK, texte: "en essai"},
		{nom: "serveur oublié", quoi: "MTA-STS", code: 200, politique: "version: STSv1\nmax_age: 9\nmode: enforce\nmx: vieux.example.org\n", txt: map[string][]string{sts: {"v=STSv1; id=1"}}, etat: Erreur, texte: "des mails sont perdus"},
		{nom: "serveur oublié, essai", quoi: "MTA-STS", code: 200, politique: "version: STSv1\nmax_age: 9\nmode: testing\nmx: *.sous.example.org\n", txt: map[string][]string{sts: {"v=STSv1; id=1"}}, etat: Attention, texte: "n'est pas dans la liste"},
		{nom: "page absente", quoi: "MTA-STS", code: 404, txt: map[string][]string{sts: {"v=STSv1; id=1"}}, etat: Attention, texte: "ne se lit pas"},
		{nom: "deux", quoi: "MTA-STS", code: 200, txt: map[string][]string{sts: {"v=STSv1; id=1", "v=STSv1; id=2"}}, etat: Attention, texte: "deux fois"},
		{nom: "vide", quoi: "MTA-STS", code: 200, politique: "mx: mail.example.org", txt: map[string][]string{sts: {"v=STSv1; id=1"}}, etat: Attention, texte: "mal écrit"},
		{nom: "sans durée", quoi: "MTA-STS", code: 200, politique: "version: STSv1\nmode: enforce\nmx: mail.example.org", txt: map[string][]string{sts: {"v=STSv1; id=1"}}, etat: Attention, texte: "mal écrit"},
		{nom: "coupé", quoi: "MTA-STS", code: 200, politique: "version: STSv1\nmax_age: 9\nmode: none", txt: map[string][]string{sts: {"v=STSv1; id=1"}}, texte: "coupé"},
		{nom: "injoignable", quoi: "MTA-STS", txt: map[string][]string{sts: {"v=STSv1; id=1"}}, etat: Attention, texte: "ne se lit pas"},
		{nom: "muet", quoi: "MTA-STS", txt: map[string][]string{sts: {"panne"}}, texte: pasDeReponse},
		{nom: "rapports", quoi: "TLS-RPT", txt: map[string][]string{rpt: {"v=TLSRPTv1; rua=mailto:x@example.org"}}, etat: OK, texte: "rapports demandés"},
		{nom: "sans adresse", quoi: "TLS-RPT", txt: map[string][]string{rpt: {"v=TLSRPTv1;"}}, etat: Attention, texte: "aucun rapport"},
		{nom: "signé", quoi: "DNSSEC", dns: map[string][][]byte{ds + d: {{1}}}, etat: OK, texte: "signé"},
		{nom: "dns muet", quoi: "DNSSEC", dns: map[string][][]byte{ds + d: {nil}}, texte: pasDeReponse},
		{nom: "bon", quoi: "DANE", dns: map[string][][]byte{ds + d: {{1}}, tlsa: {{3, 1, 1, 9}}}, etat: OK, texte: "annoncé"},
		{nom: "pas signé", quoi: "DANE", dns: map[string][][]byte{tlsa: {{3, 1, 1, 9}}}, etat: Attention, texte: "pas signé"},
		{nom: "usage", quoi: "DANE", dns: map[string][][]byte{ds + d: {{1}}, tlsa: {{1, 1, 1, 9}}}, etat: Attention, texte: "ignorent"},
		{nom: "en partie", quoi: "DANE", txt: map[string][]string{"mx:" + d: {"mail.example.org.", "autre.example.org."}}, dns: map[string][][]byte{ds + d: {{1}}, tlsa: {{3, 1, 1, 9}}}, etat: Attention, texte: "une partie"},
	} {
		f.noms, politique, code, dns = map[string][]string{}, x.politique, x.code, map[string][][]byte{}
		for k, v := range base {
			f.noms[k] = v
		}
		for k, v := range x.txt {
			f.noms[k] = v
		}
		for k, v := range x.dns { // « 43 nom » → nom du genre
			g, nom, _ := strings.Cut(k, " ")
			dns[map[string]string{"43": typeDS.String(), "52": typeTLSA.String()}[g]+" "+nom] = v
		}
		r := s.domaine(t.Context(), d, Cle{}, Domaine{}, t0)
		vu := false
		for _, p := range r.Livraison() {
			if p.Nom == x.quoi {
				if vu = true; p.Etat != x.etat || !strings.Contains(p.Texte, x.texte) {
					t.Errorf("%s, %s : %+v", x.quoi, x.nom, *p.Point)
				}
			}
		}
		if !vu {
			t.Errorf("%s, %s : pas montré", x.quoi, x.nom)
		}
	}
}

func TestChangements(t *testing.T) {
	const d = "example.org"
	f := &fauxDNS{noms: map[string][]string{"mx:" + d: {"mail.example.org."}, "txt:" + d: {"v=spf1 mx -all"}, "txt:_dmarc." + d: {"v=DMARC1; p=reject"}, "txt:dkim._domainkey." + d: {"v=DKIM1; p=MIIB" + strings.Repeat("A", 400)}}}
	s := &Suivi{DNS: f}
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	jour := func(n int, avant Domaine) Domaine {
		x := t0.AddDate(0, 0, n)
		r, _ := s.domaine(t.Context(), d, Cle{}, avant, x).garder(avant, x)
		return r
	}
	r := jour(1, jour(0, Domaine{}))
	if len(r.Changements) != 0 {
		t.Fatalf("rien n'a changé : %+v", r.Changements)
	}
	// Une panne n'est pas un changement, ni son retour.
	f.noms["txt:"+d] = []string{"panne"}
	r = jour(2, r)
	f.noms["txt:"+d] = []string{"v=spf1 mx -all"}
	if r = jour(3, r); len(r.Changements) != 0 {
		t.Fatalf("panne prise pour un changement : %+v", r.Changements)
	}
	f.noms["txt:"+d] = []string{"v=spf1 mx include:pub.example.com -all"}
	f.noms["txt:dkim._domainkey."+d] = []string{"v=DKIM1; p=MIIB" + strings.Repeat("A", 399) + "B"}
	delete(f.noms, "txt:_dmarc."+d)
	r = jour(4, r)
	var l []string
	for _, c := range r.Changements {
		l = append(l, c.Quoi)
		if len(c.Avant) > 250 || c.Avant == c.Apres {
			t.Errorf("%+v", c)
		}
	}
	if strings.Join(l, ",") != "SPF,DKIM,DMARC" || r.Changements[2].Apres != "" || r.Changements[0].Avant != "v=spf1 mx -all" {
		t.Errorf("%+v", r.Changements)
	}
	if r = jour(40, r); len(r.Changements) != 0 {
		t.Errorf("gardés trop longtemps : %+v", r.Changements)
	}
}

func TestCleDKIM(t *testing.T) {
	const d = "example.org"
	f := &fauxDNS{}
	s := &Suivi{DNS: f}
	for _, x := range []struct{ txt, publique, etat, texte string }{
		{"v=DKIM1; k=rsa; t=s; p=AA BB", "AABB", OK, "la même"},
		{"v=DKIM1; t=y:s; p=AABB", "AABB", Attention, "mode essai"},
		{"v=DKIM1; p=", "AABB", Erreur, "retirée"},
		{"v=DKIM1; p=CC", "AABB", Erreur, "n'est pas celle"},
		{"v=DKIM1; t=y; p=AABB", "", Attention, "mode essai"},
	} {
		f.noms = map[string][]string{"txt:dkim._domainkey." + d: {x.txt}}
		if p := s.dkim(t.Context(), d, Cle{"dkim", x.publique}, Point{}, true); p.Etat != x.etat || !strings.Contains(p.Texte, x.texte) {
			t.Errorf("%s : %+v", x.txt, p)
		}
	}
}

// Vrai échange avec un serveur DNS, UDP coupé puis TCP.
func TestDemander(t *testing.T) {
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	tcp, err := net.Listen("tcp", udp.LocalAddr().String())
	if err != nil {
		t.Skip("port TCP pris")
	}
	defer tcp.Close()
	var mu sync.Mutex
	code, court, menteur := dnsmessage.RCodeSuccess, true, false
	regler := func(c dnsmessage.RCode, k, m bool) {
		mu.Lock()
		defer mu.Unlock()
		code, court, menteur = c, k, m
	}
	repondre := func(q []byte, enUDP bool) []byte {
		mu.Lock()
		defer mu.Unlock()
		coupe := court && enUDP
		var m dnsmessage.Message
		if m.Unpack(q) != nil {
			return nil
		}
		m.Response, m.Truncated, m.RCode = true, coupe, code
		if menteur {
			m.ID++
		}
		if !coupe && code == dnsmessage.RCodeSuccess {
			h := dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Class: dnsmessage.ClassINET, TTL: 60}
			m.Answers = []dnsmessage.Resource{{Header: h, Body: &dnsmessage.CNAMEResource{CNAME: h.Name}}, {Header: h, Body: &dnsmessage.UnknownResource{Type: typeTLSA, Data: []byte{3, 1, 1, 7}}}}
		}
		b, _ := m.Pack()
		return b
	}
	go func() {
		b := make([]byte, 600)
		for {
			n, a, err := udp.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = udp.WriteTo(repondre(b[:n], true), a)
		}
	}()
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			var n [2]byte
			_, _ = io.ReadFull(c, n[:])
			b := make([]byte, binary.BigEndian.Uint16(n[:]))
			_, _ = io.ReadFull(c, b)
			r := repondre(b, false)
			_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(r))), r...))
			_ = c.Close()
		}
	}()
	srv := udp.LocalAddr().String()
	for range 2 {
		if l, err := demander(t.Context(), &net.Dialer{}, srv, "_25._tcp.mail.example.org", typeTLSA, true); err != nil || len(l) != 1 || string(l[0]) != "\x03\x01\x01\x07" {
			t.Error(l, err)
		}
		regler(dnsmessage.RCodeSuccess, false, false)
	}
	regler(dnsmessage.RCodeNameError, false, false)
	if l, err := demander(t.Context(), &net.Dialer{}, srv, "example.org", typeDS, true); err != nil || l != nil {
		t.Error("nom absent :", l, err)
	}
	regler(dnsmessage.RCodeServerFailure, false, false)
	if _, err := demander(t.Context(), &net.Dialer{}, srv, "example.org", typeDS, true); err == nil {
		t.Error("panne tue")
	}
	regler(dnsmessage.RCodeSuccess, false, true)
	if _, err := demander(t.Context(), &net.Dialer{}, srv, "example.org", typeTLSA, true); err == nil {
		t.Error("autre numéro accepté")
	}
}

// Un nom DKIM qui ne répond pas, un ordre différent ou une clé qu'on ne connaît
// plus ne sont pas des changements.
func TestFauxChangements(t *testing.T) {
	const d = "example.org"
	f := &fauxDNS{noms: map[string][]string{"mx:" + d: {"mail.example.org."}, "txt:" + d: {"v=spf1 mx -all", "v=spf1 a -all"}, "txt:perso._domainkey." + d: {"v=DKIM1; p=AA"}, "txt:google._domainkey." + d: {"v=DKIM1; p=BB"}}}
	s := &Suivi{DNS: f}
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	var r Domaine
	tour := func(n int, c Cle) {
		t.Helper()
		b, err := json.Marshal(r) // écrit puis relu, comme en vrai
		if err != nil {
			t.Fatal(err)
		}
		var avant Domaine
		if err := json.Unmarshal(b, &avant); err != nil {
			t.Fatal(err)
		}
		x := t0.AddDate(0, 0, n)
		if r, _ = s.domaine(t.Context(), d, c, avant, x).garder(avant, x); len(r.Changements) != 0 {
			t.Fatalf("tour %d : %+v", n, r.Changements)
		}
	}
	tour(0, Cle{"perso", "AA"})
	f.noms["txt:"+d] = []string{"v=spf1 a -all", "v=spf1 mx -all"}
	tour(1, Cle{}) // serveur de messagerie muet : sa clé n'est plus connue
	f.noms["txt:perso._domainkey."+d] = []string{"panne"}
	tour(2, Cle{})
	f.noms["txt:perso._domainkey."+d] = []string{"v=DKIM1; p=AA"}
	tour(3, Cle{})
}

func TestReglesFaibles(t *testing.T) {
	const d = "example.org"
	f := &fauxDNS{}
	s := &Suivi{DNS: f}
	for txt, voulu := range map[string]string{"p=reject": OK, "p=reject; pct=100": OK, "p=reject; pct=1": Attention, "p=quarantine; pct=0": Attention, "p=reject; t=y": Attention, "p=none": Attention, "p=reject; pct=x": OK} {
		f.noms = map[string][]string{"txt:_dmarc." + d: {"v=DMARC1; " + txt}}
		if p := s.dmarc(t.Context(), d); p.Etat != voulu {
			t.Errorf("%s : %+v", txt, p)
		}
	}
	for txt, bon := range map[string]bool{"ip:192.0.2.1 -all": false, "ip4:192.0.2.1 -all": true, "ip4:192.0.2.0/24 ip6:2001:db8::/32 -all": true, "ip4:2001:db8::1 -all": false, "ip4 -all": false, "a mx/24 a:x.example.org/24 ptr -all": true,
		"include: -all": false, "-all bidule": false, "- -all": false, "exp=x.example.org -all": true, "ip4:192.0.2.1/33 -all": false, "ip4:192.0.2.1, -all": false, "?all": true} {
		f.noms = map[string][]string{"txt:" + d: {"v=spf1 " + txt}}
		if p := s.spf(t.Context(), d); strings.Contains(p.Texte, "mal écrit") == bon {
			t.Errorf("%s : %+v", txt, p)
		}
	}
}

// SPEC § 394 : les serveurs DNS changent, c'est noté une fois ; ni l'ordre, ni
// une panne, ni une réponse vide ne comptent.
func TestServeursDNSChanges(t *testing.T) {
	const d = "www.example.org" // les serveurs sont ceux du domaine principal
	f := &fauxDNS{noms: map[string][]string{"ns:example.org": {"NS2.exemple.net.", "ns1.exemple.net."}}}
	s := &Suivi{DNS: f}
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	r := s.domaine(t.Context(), d, Cle{}, Domaine{}, t0)
	if r.ServeursDNS() != "ns1.exemple.net, ns2.exemple.net" || len(r.Changements) != 0 {
		t.Fatalf("premier relevé : %+v", r)
	}
	for i, l := range [][]string{{"ns1.exemple.net.", "ns2.exemple.net."}, {"panne"}, nil} {
		f.noms["ns:example.org"] = l
		if r = s.domaine(t.Context(), d, Cle{}, r, t0); len(r.Changements) != 0 || r.ServeursDNS() == "" {
			t.Fatalf("cas %d : %+v", i, r)
		}
	}
	f.noms["ns:example.org"] = []string{"ns1.voleur.example."}
	for range 2 {
		r = s.domaine(t.Context(), d, Cle{}, r, t0)
	}
	if len(r.Changements) != 1 || r.Changements[0].Quoi != "NS" || r.Changements[0].Avant != "ns1.exemple.net, ns2.exemple.net" || r.Changements[0].Apres != "ns1.voleur.example" {
		t.Fatalf("changement : %+v", r.Changements)
	}
}

// systemd-resolved refuse les questions DNSSEC : on demande derrière lui.
func TestServeursDNS(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	for f, x := range map[string]string{a: "# local\nnameserver 127.0.0.53\noptions edns0\n", b: "nameserver 192.0.2.1\nnameserver 2001:db8::1\nnameserver 127.0.0.53\nnameserver 192.0.2.9\nsearch .\n"} {
		if err := os.WriteFile(f, []byte(x), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if l := strings.Join(serveursDNS(a, b), " "); l != "127.0.0.53:53 192.0.2.1:53 [2001:db8::1]:53" {
		t.Error(l)
	}
	if l := serveursDNS(a, filepath.Join(d, "absent")); len(l) != 1 {
		t.Error(l)
	}
}

type fauxNS struct {
	zone string
	l    []*net.NS
}

func (f *fauxNS) LookupNS(_ context.Context, nom string) ([]*net.NS, error) {
	f.zone = nom
	if f.l == nil {
		return nil, errors.New("panne")
	}
	return f.l, nil
}

// Dans Docker, la question DS va aux serveurs de l'extension (SPEC § 413). Un
// serveur qui n'y fait pas autorité ne doit pas faire croire « pas signé ».
func TestAuRegistre(t *testing.T) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go func() {
		b := make([]byte, 600)
		for {
			n, a, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(b[:n]) != nil || m.RecursionDesired {
				continue
			}
			m.Response, m.Authoritative = true, true
			switch nom := m.Questions[0].Name; nom.String() {
			case "signe.example.":
				m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: nom, Class: dnsmessage.ClassINET}, Body: &dnsmessage.UnknownResource{Type: typeDS, Data: []byte{1, 2, 13, 2, 9}}}}
			case "ailleurs.example.":
				m.Authoritative = false
			}
			r, _ := m.Pack()
			_, _ = c.WriteTo(r, a)
		}
	}()
	_, port, _ := net.SplitHostPort(c.LocalAddr().String())
	ns := &fauxNS{l: []*net.NS{{Host: "127.0.0.1."}}}
	for nom, voulu := range map[string]int{"signe.example": 1, "libre.example.": 0, "ailleurs.example": -1, "example": -1} {
		l, err := auRegistre(t.Context(), ns, &net.Dialer{}, port, nom)
		if n := len(l); (err != nil) != (voulu < 0) || err == nil && n != voulu {
			t.Errorf("%s : %v %v", nom, l, err)
		}
	}
	if ns.zone != "example." {
		t.Error("zone demandée :", ns.zone)
	}
	// Une adresse interne donnée par le DNS est refusée.
	garde := &net.Dialer{Control: adresses.Controle(adresses.InterditeServeur, "interne refusée")}
	if _, err := auRegistre(t.Context(), ns, garde, port, "signe.example"); err == nil {
		t.Error("adresse interne acceptée")
	}
	for _, x := range []*fauxNS{{}, {l: []*net.NS{}}} {
		if _, err := auRegistre(t.Context(), x, &net.Dialer{}, port, "signe.example"); err == nil {
			t.Error("panne tue")
		}
	}
}
