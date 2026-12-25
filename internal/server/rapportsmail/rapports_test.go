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
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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
	w, _ := gzip.NewWriterLevel(&o, gzip.BestSpeed)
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
	if n, _, err := s.Garder(ctx, essaiT, l); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	if n, _, err := s.Garder(ctx, essaiT, l); n != 0 || err != nil {
		t.Error("gardés deux fois", n, err)
	}
	for _, x := range []Rapport{{Genre: DMARC, Organisme: "x", Numero: "1", Domaine: "example.net", Fin: essaiT.Unix()}, // pas à vous
		{Genre: DMARC, Organisme: "x", Numero: "2", Domaine: "xexample.org", Fin: essaiT.Unix()},
		{Genre: DMARC, Organisme: "x", Numero: "3", Domaine: "example.org", Fin: essaiT.Add(-Garde - time.Hour).Unix()},
		{Genre: DMARC, Organisme: "x", Numero: "4", Domaine: "example.org", Fin: essaiT.Add(72 * time.Hour).Unix()}} {
		if n, _, err := s.Garder(ctx, essaiT, []*Rapport{&x}); n != 0 || err != nil {
			t.Errorf("gardé : %+v %v", x, err)
		}
	}
	b, err := s.Bilans(ctx, essaiT.Add(-30*24*time.Hour), 1, func(ip string) bool { return ip == "198.51.100.66" })
	if err != nil || len(b) != 1 {
		t.Fatal(b, err)
	}
	if x := b[0]; x.N != 49 || x.Bons != 42 || x.Taux() != 85 || x.NbSources != 2 || len(x.Sources) != 1 || x.Sources[0].Etat() != "ok" || x.TLSReussies != 31 || x.TLSRatees != 2 || len(x.EchecsTLS) != 1 || x.Politique != "none" || !x.VousRatez {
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
	refuses  map[int]bool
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
			if f.refuses[u] {
				dire("%s NO [SERVERBUG] Internal error", marque)
				continue
			}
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
	domaines, errDomaines := []string{}, error(nil)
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
	s.Domaines = func(context.Context) ([]string, error) { return domaines, errDomaines }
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
	// Vos domaines pas encore connus : rien n'est lu, donc rien n'est perdu.
	if err := s.Tour(ctx, essaiT); err == nil || s.Etat().Lus != 0 {
		t.Error("lu sans domaine", err)
	}
	domaines, errDomaines = []string{"example.org"}, errors.New("base occupée")
	if err := s.Tour(ctx, essaiT); err == nil || s.Etat().Lus != 0 {
		t.Error("lu sans domaine", err)
	}
	// Domaine écrit après une première lecture : tout est relu.
	domaines, errDomaines = []string{"example.net"}, nil
	if err := s.Tour(ctx, essaiT); err != nil || s.Etat().Neufs != 0 || s.Etat().Autres != 2 {
		t.Errorf("%v %+v", err, s.Etat())
	}
	domaines = []string{"example.net", "example.org"}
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
	// Message qui a fait tomber mirador : sauté au redémarrage. Message refusé
	// par le serveur : il ne retient pas les suivants.
	f.validite, f.refuses = "9", map[int]bool{4: true}
	if err := s.noter(ctx, "essai", r.lieu()+"|9|3"); err != nil {
		t.Fatal(err)
	}
	if err := s.Tour(ctx, essaiT); err != nil || s.Etat().Lus != 1 || s.Etat().Ignores != 2 {
		t.Errorf("%v %+v", err, s.Etat())
	}
	f.validite, f.refuses = "10", map[int]bool{3: true, 4: true, 9: true}
	if err := s.Tour(ctx, essaiT); err == nil {
		t.Error("tout refusé, sans le dire")
	}
	f.refuses = nil
	if err := s.Tour(ctx, essaiT); err != nil || s.Etat().Lus != 3 {
		t.Errorf("%v %+v", err, s.Etat())
	}
	// Des milliers de messages : les numéros tiennent sur une très longue ligne.
	f.messages = map[int][]byte{}
	for u := range 20_000 {
		f.messages[u+1_000_000] = nil
	}
	if n, err := s.Essayer(ctx, r, mdp, essaiT); n != 20_000 || err != nil {
		t.Error(n, err)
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

// Quelques kilo-octets ne remplissent pas la mémoire et ne prennent pas des
// minutes.
func TestPieges(t *testing.T) {
	remplir := func(debut, motif, fin string) []byte {
		return []byte(debut + strings.Repeat(motif, (tailleClaire-1000)/len(motif)) + fin)
	}
	blanc := bytes.Repeat([]byte(" "), tailleClaire-1000)
	var cinquante [][]byte
	un := gz(blanc)
	for range maxParts {
		cinquante = append(cinquante, un)
	}
	for nom, b := range map[string][]byte{
		"record vides":         gz(remplir("<feedback>", "<record/>", "</feedback>")),
		"policies vides":       gz(remplir(`{"organization-name":"a","policies":[`, "{},", "{}]}")),
		"noms mx":              gz(remplir(`{"organization-name":"a","policies":[{"policy":{"mx-host":[`, `"",`, `""]}}]}`)),
		"latin-1":              gz(remplir("<feedback>", "\xe9", "</feedback>")),
		"sous le plafond":      []byte("<feedback>" + strings.Repeat("<record/>", maxBalises-10) + "</feedback>"),
		"json sous le plafond": []byte(`{"organization-name":"a","policies":[` + strings.Repeat("{},", maxValeurs/2-10) + "{}]}"),
		"50 bombes":            zipper(cinquante...),
		"message":              courrier(zipper(cinquante...)),
	} {
		var avant, apres runtime.MemStats
		runtime.ReadMemStats(&avant)
		debut := time.Now()
		l, err := Fichier(b)
		runtime.ReadMemStats(&apres)
		mo := (apres.TotalAlloc - avant.TotalAlloc) >> 20
		t.Logf("%s : %d octets reçus, %d Mo, %v, %v", nom, len(b), mo, time.Since(debut).Round(time.Millisecond), err)
		if err == nil || mo > 100 || time.Since(debut) > 10*time.Second {
			t.Errorf("%s : %d rapports, %d Mo", nom, len(l), mo)
		}
	}
}

// Rapports honnêtes, mais pas tout à fait dans les règles.
func TestRapportsMalFaits(t *testing.T) {
	x, j := exemple(t, "dmarc.xml"), exemple(t, "tls.json")
	accent := bytes.Replace(bytes.Replace(x, []byte("UTF-8"), []byte("ISO-8859-1"), 1), []byte("<org_name>fournisseur.example"), []byte("<org_name>H\xe9bergeur"), 1)
	texte := func(piece []byte) []byte {
		return bytes.Replace(courrier(piece), []byte("application/gzip"), []byte("text/plain"), 1)
	}
	for nom, b := range map[string][]byte{"accent": accent, "gzip suivi de zéros": append(gz(x), make([]byte, 100)...), "date sans fuseau": bytes.ReplaceAll(j, []byte(`Z"`), []byte(`"`)),
		"gzip dit texte": texte(gz(x)), "xml dit texte": texte(append([]byte("\r\n"), x...))} {
		if l, err := Fichier(b); err != nil || len(l) != 1 || nom == "accent" && l[0].Organisme != "Hébergeur" || l[0].Fin < 1798156700 {
			t.Errorf("%s : %+v %v", nom, l, err)
		}
	}
}

// Des rapports énormes ne remplissent pas le disque.
func TestPlein(t *testing.T) {
	s, ctx := banc(t), t.Context()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`CREATE TABLE lourd AS WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 210) SELECT zeroblob(1048576) AS b FROM n`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	l, _ := Fichier(exemple(t, "dmarc.xml"))
	if p, err := s.plein(ctx); !p || err != nil {
		t.Error("pas plein", err)
	}
	if n, _, err := s.Garder(ctx, essaiT, l); n != 0 || err != nil {
		t.Error(n, err)
	}
	if _, err := s.DB.Exec(`DROP TABLE lourd`); err != nil {
		t.Fatal(err)
	}
	if n, _, err := s.Garder(ctx, essaiT, l); n != 1 || err != nil {
		t.Error("toujours plein", n, err)
	}
}
