// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/rapportsmail"
)

// imapVide : une boîte sans message, qui dit oui à tout.
func imapVide(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	fmt.Fprint(c, "* OK prêt\r\n")
	for {
		var ligne string
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				return
			}
			l = strings.TrimRight(l, "\r\n")
			i := strings.LastIndexByte(l, '{')
			ligne += l
			if i < 0 || !strings.HasSuffix(l, "}") {
				break
			}
			n, _ := strconv.Atoi(l[i+1 : len(l)-1])
			fmt.Fprint(c, "+ OK\r\n")
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return
			}
		}
		marque, q, _ := strings.Cut(ligne, " ")
		if strings.HasPrefix(q, "CAPABILITY") {
			fmt.Fprint(c, "* CAPABILITY IMAP4rev1 UIDPLUS\r\n")
		}
		if strings.HasPrefix(q, "SELECT") || strings.HasPrefix(q, "EXAMINE") {
			fmt.Fprint(c, "* OK [UIDVALIDITY 1] oui\r\n")
		}
		fmt.Fprintf(c, "%s OK fait\r\n", marque)
	}
}

// Réglages de la boîte des rapports (SPEC § 419) : gardés tels quels, et un
// code 2FA pour effacer.
func TestReglagesBoiteRapports(t *testing.T) {
	b := nouveauBanc(t)
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	b.messagerie(t, srv)
	s := b.c.opt.Rapports
	ca := x509.NewCertPool()
	ca.AddCert(srv.Certificate())
	s.TLS = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: ca}
	s.Dial = func(context.Context, string, string) (net.Conn, error) {
		ici, la := net.Pipe()
		go imapVide(tls.Server(la, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: srv.TLS.Certificates}))
		return ici, nil
	}
	regler := func(plus ...string) rapportsmail.Reglage {
		t.Helper()
		v := url.Values{"csrf": {b.csrf(cl, cheminRapports)}, "action": {"rapports"}, "hote": {"example.com"}, "port": {"993"}, "compte": {"r@example.org"}, "mdp": {"secret-essai"}, "cadence": {"180"}, "lot": {"50"}, "apres": {""}}
		for i := 0; i < len(plus); i += 2 {
			v.Set(plus[i], plus[i+1])
		}
		b.post(cl, cheminMail, v)
		r, err := rapportsmail.LireReglage(t.Context(), b.db)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	b.quitterModeAdmin(cl)
	if r := regler(); r.Minutes() != 180 || r.ParLecture() != 50 || r.Apres != "" || !r.SansDemarrage {
		t.Fatalf("%+v", r)
	}
	_, x, _ := b.get(cl, cheminRapports)
	pageContient(t, x, []string{`<option value="180" selected>3 h`, `name="lot" type="number" min="10" max="500" required value="50"`, `data-code-si="apres=effacer"`}, []string{"secret-essai", `name="demarrage" value="1" checked`})
	// Boîte lue mais encore vide : la page le dit (SPEC § 473).
	if err := s.Tour(t.Context(), b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	_, x, _ = b.get(cl, cheminRapports)
	pageContient(t, x, []string{"La boîte est bien lue, mais aucun rapport"}, []string{"Passent DMARC", "Messages par jour", "message erreur"})
	for _, v := range [][]string{{"cadence", "7"}, {"lot", "5"}, {"lot", "501"}, {"apres", "tout"}, {"apres", rapportsmail.Effacer}} {
		if r := regler(append(v, "hote", "example.com")...); r.Minutes() != 180 || r.ParLecture() != 50 || r.Apres != "" {
			t.Errorf("%v accepté : %+v", v, r)
		}
	}
	if r := regler("apres", rapportsmail.MarquerRapports, "demarrage", "1"); r.Apres != rapportsmail.MarquerRapports || r.SansDemarrage {
		t.Errorf("marquer, sans code : %+v", r)
	}
	if r := regler("apres", rapportsmail.Effacer, "code", b.code(secret)); r.Apres != rapportsmail.Effacer {
		t.Errorf("effacer, avec le code : %+v", r)
	}
}
