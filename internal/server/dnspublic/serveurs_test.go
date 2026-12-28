// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

// certificatEssai signé par une autorité d'essai.
func certificatEssai(t *testing.T, ca *x509.Certificate, cle *ecdsa.PrivateKey, nom string, debut, fin time.Time) tls.Certificate {
	t.Helper()
	m := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{nom}, NotBefore: debut, NotAfter: fin}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b, err := x509.CreateCertificate(rand.Reader, m, ca, &k.PublicKey, cle)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{b}, PrivateKey: k}
}

// servirMail : un port de messagerie. sansTLS : le 25 sans STARTTLS.
func servirMail(c net.Conn, port string, cert tls.Certificate, sansTLS bool) {
	defer c.Close()
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	if port != "25" && port != "587" {
		x := tls.Server(c, cfg)
		_, _ = bufio.NewReader(x).ReadString('\n')
		return
	}
	r := bufio.NewReader(c)
	fmt.Fprint(c, "220 mx ESMTP\r\n")
	for {
		l, err := r.ReadString('\n')
		switch {
		case err != nil:
			return
		case strings.HasPrefix(l, "EHLO") && sansTLS:
			fmt.Fprint(c, "250 mx\r\n")
		case strings.HasPrefix(l, "EHLO"):
			fmt.Fprint(c, "250-mx\r\n250 STARTTLS\r\n")
		case strings.HasPrefix(l, "STARTTLS"):
			fmt.Fprint(c, "220 oui\r\n")
			x := tls.Server(c, cfg)
			c, r = x, bufio.NewReader(x)
		case strings.HasPrefix(l, "QUIT"):
			fmt.Fprint(c, "221 au revoir\r\n")
			return
		default:
			fmt.Fprint(c, "500 non\r\n")
		}
	}
}

func TestServeursMail(t *testing.T) {
	t0 := time.Now().Truncate(time.Second)
	jour := 24 * time.Hour
	cle, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	mca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "essai"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: t0.Add(-400 * jour), NotAfter: t0.Add(400 * jour)}
	b, err := x509.CreateCertificate(rand.Reader, mca, mca, &cle.PublicKey, cle)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(b)
	racines := x509.NewCertPool()
	racines.AddCert(ca)
	const mx = "mail.example.org"
	bon := certificatEssai(t, ca, cle, mx, t0.Add(-10*jour), t0.Add(80*jour))
	certs, muets, sansTLS := map[string]tls.Certificate{"25": bon, "465": bon, "587": bon, "993": bon}, map[string]bool{}, false
	var joints []string
	inverses := map[string][]string{"203.0.113.7": {mx + "."}, "2001:db8::7": {"vps7.example.net."}}
	f := &fauxDNS{noms: map[string][]string{mx: {"203.0.113.7", "2001:db8::7"}, "vps7.example.net": {"2001:db8::7"},
		"mx2.example.org": {"203.0.113.7"}, "relais.example.com": {"198.51.100.9"}, "dedans.example.org": {"10.0.0.3"}}}
	s := &Suivi{DNS: f, Racines: racines,
		Inverse: func(_ context.Context, a string) ([]string, error) {
			switch l := inverses[a]; {
			case l == nil:
				return nil, &net.DNSError{IsNotFound: true}
			case l[0] == "panne":
				return nil, &net.DNSError{IsTimeout: true}
			default:
				return l, nil
			}
		},
		Port: func(_ context.Context, hote, port string) (net.Conn, error) {
			f.mu.Lock()
			joints = append(joints, hote)
			f.mu.Unlock()
			if muets[port] {
				return nil, errors.New("fermé")
			}
			ici, la := net.Pipe()
			go servirMail(la, port, certs[port], sansTLS)
			return ici, nil
		}}
	var avant map[string]ServeurMail
	lire := func(dt time.Duration) (map[string]ServeurMail, bool) {
		return s.serveursMail(t.Context(), []string{mx, "dedans.example.org"}, []string{"mx2.example.org", "relais.example.com"}, nil, avant, t0.Add(dt))
	}
	voir := func(quoi string, p Point, etat, texte string) {
		t.Helper()
		if p.Etat != etat || !strings.Contains(p.Texte, texte) {
			t.Errorf("%s : %+v", quoi, p)
		}
	}
	m, muet := lire(0)
	if x := m[mx]; muet || !x.Regle || len(x.Adresses) != 2 || len(x.Ports) != len(PortsMail) {
		t.Fatalf("%+v %v", m, muet)
	}
	voir("nom inverse", m[mx].Adresses["203.0.113.7"], OK, "le bon nom")
	voir("autre nom valable", m[mx].Adresses["2001:db8::7"], Inconnu, "un autre nom")
	for _, p := range PortsMail {
		voir("port "+p, m[mx].Ports[p].Point, OK, "valable")
		if c := m[mx].Ports[p]; c.Bientot(t0) || !c.Bientot(t0.Add(67*jour)) || c.Jours(t0.Add(70*jour)) != 10 {
			t.Error(p, c)
		}
	}
	voir("bientôt fini", m[mx].Ports["993"].Vue(t0.Add(70*jour)), Attention, "expire bientôt")
	voir("fini", m[mx].Ports["993"].Vue(t0.Add(81*jour)), Erreur, "expiré")
	if _, a := m["mx2.example.org"]; !a {
		t.Error("même machine : à regarder aussi")
	}
	if _, a := m["relais.example.com"]; a || slices.Contains(joints, "relais.example.com") || slices.Contains(joints, "dedans.example.org") || !m["dedans.example.org"].Interne {
		t.Error("serveur d'un tiers ou adresse privée interrogés", joints)
	}

	// Muets : ce qui a été lu reste, une semaine.
	avant, muets["993"], inverses["203.0.113.7"] = m, true, []string{"panne"}
	m, muet = lire(jour)
	voir("port muet", m[mx].Ports["993"].Point, OK, "valable")
	voir("inverse muet", m[mx].Adresses["203.0.113.7"], OK, "le bon nom")
	if !muet {
		t.Error("à refaire dans l'heure")
	}
	m, _ = lire(8 * jour)
	voir("port muet depuis longtemps", m[mx].Ports["993"].Point, Inconnu, portMuet)
	avant = nil

	// Défauts.
	inverses["203.0.113.7"] = nil
	inverses["2001:db8::7"] = []string{"faux.example.net."}
	certs["465"] = certificatEssai(t, ca, cle, "autre.example.org", t0.Add(-jour), t0.Add(80*jour))
	certs["993"], muets["993"] = certificatEssai(t, ca, cle, mx, t0.Add(-90*jour), t0.Add(-jour)), false
	sansTLS = true
	m, _ = lire(0)
	voir("sans nom", m[mx].Adresses["203.0.113.7"], Erreur, "aucun nom")
	voir("nom qui ne revient pas", m[mx].Adresses["2001:db8::7"], Attention, "ne mène pas")
	voir("autre nom", m[mx].Ports["465"].Point, Attention, "autre nom")
	voir("expiré", m[mx].Ports["993"].Vue(t0), Erreur, "expiré")
	voir("sans chiffrement", m[mx].Ports["25"].Point, Attention, "chiffrement")
	s.Racines = x509.NewCertPool()
	sansTLS = false
	m, _ = lire(0)
	voir("fait maison", m[mx].Ports["25"].Point, Attention, "autorité")

	// Adresse web derrière un proxy : son nom inverse n'est pas jugé, sauf si un
	// domaine reçoit ses mails là.
	muets["25"], muets["465"], muets["587"], muets["993"] = true, true, true, true
	m, _ = lire(0)
	voir("proxy web", m[mx].Adresses["203.0.113.7"], Inconnu, "proxy web")
	m, _ = s.serveursMail(t.Context(), []string{mx}, []string{mx}, nil, nil, t0)
	voir("annoncé par le DNS", m[mx].Adresses["203.0.113.7"], Erreur, "aucun nom")

	// Certificat de six jours : pas « bientôt fini » à mi-vie.
	if c := (Certificat{Debut: 0, Fin: 6 * 86400}); c.Bientot(time.Unix(3*86400, 0)) || !c.Bientot(time.Unix(5*86400, 0)) {
		t.Error("certificat court")
	}
	if m, _ := s.serveursMail(t.Context(), nil, []string{mx}, []string{"203.0.113.7"}, nil, t0); m != nil {
		t.Error("rien de réglé : rien n'est regardé", m)
	}
}
