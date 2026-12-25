// SPDX-License-Identifier: GPL-3.0-or-later

package rapportsmail

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/secrets"
)

var essaiT = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func exemple(t testing.TB, nom string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", nom))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gz(b []byte) []byte {
	var o bytes.Buffer
	w := gzip.NewWriter(&o)
	_, _ = w.Write(b)
	_ = w.Close()
	return o.Bytes()
}

func zipper(fichiers ...[]byte) []byte {
	var o bytes.Buffer
	z := zip.NewWriter(&o)
	for i, b := range fichiers {
		w, _ := z.Create(fmt.Sprint(i, ".xml"))
		_, _ = w.Write(b)
	}
	_ = z.Close()
	return o.Bytes()
}

func courrier(piece []byte) []byte {
	return []byte("From: noreply@fournisseur.example\r\nSubject: Report\r\nContent-Type: multipart/mixed; boundary=\"b\"\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nBonjour\r\n--b\r\nContent-Type: application/gzip; name=x.gz\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		base64.StdEncoding.EncodeToString(piece) + "\r\n--b--\r\n")
}

func TestFichier(t *testing.T) {
	x, j := exemple(t, "dmarc.xml"), exemple(t, "tls.json")
	for nom, b := range map[string][]byte{"xml": x, "gzip": gz(x), "zip": zipper(x), "message": courrier(gz(x)), "message zip": courrier(zipper(x)),
		"BOM": append([]byte("\xef\xbb\xbf"), x...), "windows": bytes.Replace(x, []byte("UTF-8"), []byte("windows-1252"), 1)} {
		l, err := Fichier(b)
		if err != nil || len(l) != 1 {
			t.Errorf("%s : %d %v", nom, len(l), err)
			continue
		}
		r := l[0]
		if r.Genre != DMARC || r.Domaine != "example.org" || r.Organisme != "fournisseur.example" || r.Politique != "none" || r.Fin != 1798156799 || len(r.Sources) != 2 ||
			r.Sources[0] != (Source{"203.0.113.10", 42, true, true, "none", "example.org", "DKIM example.org pass, SPF example.org pass"}) ||
			r.Sources[1] != (Source{"198.51.100.66", 7, false, false, "reject", "example.org", "SPF pub.example.com softfail"}) {
			t.Errorf("%s : %+v", nom, r)
		}
	}
	for nom, b := range map[string][]byte{"json": j, "gzip": gz(j), "message": courrier(gz(j)), "mx seul": bytes.Replace(j, []byte(`["mail.example.org"]`), []byte(`"mail.example.org"`), 1)} {
		l, err := Fichier(b)
		if err != nil || len(l) != 1 || l[0].Genre != TLS || len(l[0].Liaisons) != 1 {
			t.Errorf("%s : %+v %v", nom, l, err)
			continue
		}
		if y := l[0].Liaisons[0]; y.Genre != "sts" || y.MX != "mail.example.org" || y.Reussies != 31 || y.Ratees != 2 || len(y.Echecs) != 1 || y.Echecs[0].Raison != "certificate-expired" {
			t.Errorf("%s : %+v", nom, y)
		}
	}
	// Ce qui n'est pas un rapport, ou cherche à nuire.
	bombe := gz(bytes.Repeat([]byte("<a>"), tailleClaire/3+10))
	poupee := x
	for range profondeur + 2 {
		poupee = gz(poupee)
	}
	for nom, b := range map[string][]byte{"vide": nil, "texte": []byte("bonjour"), "html": []byte("<html><body>x</body></html>"), "json": []byte(`{"a":1}`), "bombe": bombe, "zip bombe": zipper(bytes.Repeat([]byte("x"), tailleClaire+1)),
		"poupées": poupee, "gzip coupé": gz(x)[:50], "message": courrier([]byte("rien")), "sans domaine": bytes.ReplaceAll(x, []byte("<domain>example.org</domain><adkim>"), []byte("<domain>a b</domain><adkim>"))} {
		if l, err := Fichier(b); err == nil {
			t.Errorf("%s accepté : %+v", nom, l)
		}
	}
	// Entités : jamais développées, ni lues ailleurs.
	entite := bytes.Replace(x, []byte("<feedback>"), []byte(`<!DOCTYPE f [<!ENTITY e SYSTEM "file:///etc/passwd">]><feedback>`), 1)
	entite = bytes.Replace(entite, []byte("<org_name>fournisseur.example"), []byte("<org_name>a&e;"), 1)
	if l, err := Fichier(entite); err == nil && strings.Contains(l[0].Organisme, "root") {
		t.Error("entité lue")
	}
}

func FuzzFichier(f *testing.F) {
	x, j := exemple(f, "dmarc.xml"), exemple(f, "tls.json")
	for _, b := range [][]byte{x, j, gz(x), zipper(x, j), courrier(gz(j)), []byte("Content-Type: multipart/x; boundary=a\n\n--a\n\n<a")} {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		l, err := Fichier(b)
		if (err == nil) != (len(l) > 0) {
			t.Error("ni rapport ni erreur")
		}
		for _, r := range l {
			if len(r.Organisme) > 100 || strings.ContainsAny(r.Domaine, "<>\" \n") || strings.ContainsAny(r.Organisme, "\r\n") {
				t.Errorf("pas nettoyé : %+v", r)
			}
			for _, s := range r.Sources {
				if net.ParseIP(s.IP) == nil || s.N < 0 {
					t.Errorf("%+v", s)
				}
			}
		}
	})
}

func banc(t *testing.T) *Suivi {
	t.Helper()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE reglages(cle TEXT PRIMARY KEY, valeur TEXT, modifie_le INTEGER, modifie_par TEXT)`); err != nil {
		t.Fatal(err)
	}
	s := &Suivi{DB: db, Reglages: db, Cle: make([]byte, 32), Journal: slog.New(slog.DiscardHandler),
		Domaines: func(context.Context) ([]string, error) { return []string{"example.org"}, nil }}
	if err := s.Ouvrir(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGarder(t *testing.T) {
	s, ctx := banc(t), t.Context()
	un, _ := Fichier(exemple(t, "dmarc.xml"))
	deux, _ := Fichier(exemple(t, "tls.json"))
	l := append(un, deux...)
	if n, err := s.Garder(ctx, essaiT, l); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := s.Garder(ctx, essaiT, l); n != 0 || err != nil {
		t.Error("gardés deux fois", n, err)
	}
	for _, x := range []Rapport{{Genre: DMARC, Organisme: "x", Numero: "1", Domaine: "example.net", Fin: essaiT.Unix()}, // pas à vous
		{Genre: DMARC, Organisme: "x", Numero: "2", Domaine: "xexample.org", Fin: essaiT.Unix()},
		{Genre: DMARC, Organisme: "x", Numero: "3", Domaine: "example.org", Fin: essaiT.Add(-Garde - time.Hour).Unix()},
		{Genre: DMARC, Organisme: "x", Numero: "4", Domaine: "example.org", Fin: essaiT.Add(72 * time.Hour).Unix()}} {
		if n, err := s.Garder(ctx, essaiT, []*Rapport{&x}); n != 0 || err != nil {
			t.Errorf("gardé : %+v %v", x, err)
		}
	}
	b, err := s.Bilans(ctx, essaiT.Add(-30*24*time.Hour), 1)
	if err != nil || len(b) != 1 {
		t.Fatal(b, err)
	}
	if x := b[0]; x.N != 49 || x.Bons != 42 || x.Taux() != 85 || x.NbSources != 2 || len(x.Sources) != 1 || x.Sources[0].Etat() != "ok" || x.TLSReussies != 31 || x.TLSRatees != 2 || len(x.EchecsTLS) != 1 || x.Politique != "none" {
		t.Errorf("%+v", x)
	}
	if m, err := s.RatesDeVosServeurs(ctx, essaiT, []string{"198.51.100.66", "203.0.113.10"}); err != nil || m["example.org"] != 7 {
		t.Error("ratés de vos serveurs", m, err)
	}
	if m, _ := s.RatesDeVosServeurs(ctx, essaiT, []string{"203.0.113.10"}); len(m) != 0 {
		t.Error("rien à signaler", m)
	}
	if err := s.purger(ctx, essaiT.Add(Garde+48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT (SELECT count(*) FROM sources) + (SELECT count(*) FROM liaisons)`).Scan(&n); err != nil || n != 0 {
		t.Error("reste après la purge", n, err)
	}
}

// fauxIMAP : les réponses que Dovecot 2.4 et Stalwart 1.3 ont données ici.
type fauxIMAP struct {
	validite string
	messages map[int][]byte
	demandes []string
	mdp      string
}

func (f *fauxIMAP) servir(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	dire := func(s string, a ...any) { fmt.Fprintf(c, s+"\r\n", a...) }
	dire("* OK [CAPABILITY IMAP4rev1 LITERAL+] prêt")
	for {
		var ligne string
		for { // les blocs d'arguments
			l, err := r.ReadString('\n')
			if err != nil {
				return
			}
			l = strings.TrimRight(l, "\r\n")
			i := strings.LastIndexByte(l, '{')
			if i < 0 || !strings.HasSuffix(l, "}") {
				ligne += l
				break
			}
			n, _ := strconv.Atoi(l[i+1 : len(l)-1])
			dire("+ OK")
			b := make([]byte, n)
			if _, err := io.ReadFull(r, b); err != nil {
				return
			}
			ligne += l[:i] + fmt.Sprintf("%q", b)
		}
		marque, q, _ := strings.Cut(ligne, " ")
		f.demandes = append(f.demandes, q)
		switch {
		case strings.HasPrefix(q, "LOGIN"):
			if !strings.HasSuffix(q, fmt.Sprintf("%q", f.mdp)) {
				dire("%s NO [AUTHENTICATIONFAILED] Authentication failed.", marque)
				continue
			}
		case strings.HasPrefix(q, "EXAMINE"):
			if !strings.Contains(q, "INBOX") {
				dire("%s NO [NONEXISTENT] Mailbox doesn't exist", marque)
				continue
			}
			dire("* %d EXISTS\r\n* OK [UIDVALIDITY %s] UIDs valid", len(f.messages), f.validite)
		case strings.HasPrefix(q, "UID SEARCH"):
			s := "* SEARCH"
			for u := range f.messages {
				s += " " + strconv.Itoa(u)
			}
			dire("%s", s)
		case strings.Contains(q, "RFC822.SIZE"):
			for u, b := range f.messages {
				dire("* %d FETCH (UID %d RFC822.SIZE %d)", u, u, len(b))
			}
		case strings.Contains(q, "BODY.PEEK[]"):
			u, _ := strconv.Atoi(strings.Fields(q)[2])
			dire("* %d FETCH (UID %d BODY[] {%d}\r\n%s)", u, u, len(f.messages[u]), f.messages[u])
		case q == "LOGOUT":
			dire("* BYE\r\n%s OK", marque)
			return
		}
		dire("%s OK fait", marque)
	}
}

func TestBoite(t *testing.T) {
	const mdp = `m"dp\é`
	x := exemple(t, "dmarc.xml")
	f := &fauxIMAP{validite: "7", mdp: mdp, messages: map[int][]byte{3: courrier(gz(x)), 4: []byte("From: a\r\n\r\nbonjour"), 9: courrier(gz(exemple(t, "tls.json")))}}
	srv := httptest.NewTLSServer(nil) // pour son certificat
	defer srv.Close()
	ecoute, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ecoute.Close()
	go func() {
		for {
			c, err := ecoute.Accept()
			if err != nil {
				return
			}
			f.servir(tlsServeur(c, srv))
		}
	}()
	s, ctx := banc(t), t.Context()
	s.TLS = tlsClient(srv)
	s.Dial = func(ctx context.Context, r, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, r, ecoute.Addr().String())
	}
	r := Reglage{Hote: "example.com", Port: 993, Compte: "rapports@example.org", Dossier: "INBOX"}
	if _, err := s.Essayer(ctx, r, "faux", essaiT); err == nil || !strings.Contains(err.Error(), "mot de passe refusé") {
		t.Error("faux mot de passe :", err)
	}
	r.Dossier = "Autre"
	if _, err := s.Essayer(ctx, r, mdp, essaiT); err == nil || !strings.Contains(err.Error(), "introuvable") {
		t.Error("dossier :", err)
	}
	r.Dossier = "INBOX"
	if n, err := s.Essayer(ctx, r, mdp, essaiT); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	if r.Mdp, err = secrets.Chiffrer(s.Cle, UsageMdp, mdp); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	if _, err := s.DB.Exec(`INSERT INTO reglages VALUES (?, ?, 0, '')`, CleReglage, string(b)); err != nil {
		t.Fatal(err)
	}
	if err := s.Tour(ctx, essaiT); err != nil {
		t.Fatal(err)
	}
	if e := s.Etat(); e.Lus != 3 || e.Neufs != 2 || e.Ignores != 1 || e.Erreur != "" {
		t.Errorf("%+v", e)
	}
	// Rien de neuf : rien n'est relu.
	f.demandes = nil
	if err := s.Tour(ctx, essaiT); err != nil || s.Etat().Lus != 0 {
		t.Error(err, s.Etat())
	}
	for _, q := range f.demandes {
		if strings.Contains(q, "BODY") {
			t.Error("relu :", q)
		}
	}
	// Boîte refaite : numérotation nouvelle, tout est relu, rien en double.
	f.validite = "8"
	if err := s.Tour(ctx, essaiT); err != nil || s.Etat().Lus != 3 || s.Etat().Neufs != 0 {
		t.Error(err, s.Etat())
	}
	for _, q := range f.demandes {
		if m := strings.Fields(q)[0]; m != "LOGIN" && m != "EXAMINE" && m != "UID" && m != "LOGOUT" || strings.Contains(q, "STORE") || strings.Contains(q, "BODY[") {
			t.Error("autre chose que lire :", q)
		}
	}
	// Certificat d'un autre : refusé.
	s.TLS = nil
	if err := s.Tour(ctx, essaiT); err == nil || s.Etat().Erreur == "" {
		t.Error("certificat inconnu accepté")
	}
}
