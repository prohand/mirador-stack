// SPDX-License-Identifier: GPL-3.0-or-later

package diagnostic

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// direct : transport sans proxy (celui de l'environnement de test ignoré).
func direct() *http.Transport { return &http.Transport{} }

const tokenTest = "token-de-test-assez-long-0123456789"

// banc : faux mirador-server en HTTPS local, qui répond à la demande de
// version comme le vrai (200 si le token est bon, sinon le texte du
// serveur).
type banc struct {
	srv     *httptest.Server
	opts    Options
	requete *http.Request
}

func nouveauBanc(t *testing.T, repondre func(w http.ResponseWriter, r *http.Request)) *banc {
	t.Helper()
	b := &banc{}
	b.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.requete = r
		if repondre != nil {
			repondre(w, r)
			return
		}
		if r.URL.Path != protocole.CheminMaj || r.Header.Get("Authorization") != "Bearer "+tokenTest {
			http.Error(w, "token refusé", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	// L'étape TCP ouvre et ferme une connexion : pas de bruit au journal.
	b.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	b.srv.StartTLS()
	t.Cleanup(b.srv.Close)
	dossier := t.TempDir()
	fichier := filepath.Join(dossier, "token")
	if err := os.WriteFile(fichier, []byte(tokenTest+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(b.srv.Certificate())
	b.opts = Options{
		Serveur:      b.srv.URL,
		FichierToken: fichier,
		Transport:    &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}},
		Delai:        3 * time.Second,
	}
	return b
}

// etape : résultat d'une étape par son nom (échec du test s'il manque).
func etape(t *testing.T, etapes []Etape, nom string) Etape {
	t.Helper()
	for _, e := range etapes {
		if e.Nom == nom {
			return e
		}
	}
	t.Fatalf("étape %q absente : %+v", nom, etapes)
	return Etape{}
}

func texte(etapes []Etape) (string, int) {
	var b bytes.Buffer
	code := Ecrire(&b, "mirador-agent", etapes)
	return b.String(), code
}

func TestToutVaBien(t *testing.T) {
	b := nouveauBanc(t, nil)
	b.opts.Empreinte = "empreinte-test"
	etapes := Lancer(context.Background(), b.opts)
	for _, nom := range []string{"Adresse", "Proxy", "TCP", "TLS", "Token", "Heure"} {
		if e := etape(t, etapes, nom); e.Etat != OK {
			t.Errorf("%s : %v %q", nom, e.Etat, e.Detail)
		}
	}
	// 127.0.0.1 : pas de DNS.
	if e := etape(t, etapes, "DNS"); e.Etat != Saute {
		t.Errorf("DNS : %v", e.Etat)
	}
	// Mêmes en-têtes que le service (empreinte : sinon un token lié serait
	// refusé à tort).
	if b.requete.Header.Get(protocole.EnteteEmpreinte) != "empreinte-test" || b.requete.Method != http.MethodGet {
		t.Errorf("requête : %s %v", b.requete.Method, b.requete.Header)
	}
	sortie, code := texte(etapes)
	if code != 0 || !strings.Contains(sortie, "tout est bon") {
		t.Errorf("code %d :\n%s", code, sortie)
	}
	// Le token n'est jamais affiché.
	if strings.Contains(sortie, tokenTest) {
		t.Error("token affiché")
	}
}

func TestTokenRefuse(t *testing.T) {
	cas := []struct {
		code       int
		msg, cherc string
	}{
		{http.StatusUnauthorized, "token refusé", "approuvée"},
		{http.StatusForbidden, "adresse non autorisée", "autoriser la nouvelle adresse"},
		{http.StatusForbidden, "token lié à une autre machine", "délier"},
		{http.StatusForbidden, "Forbidden", "bloque l'agent"},
		{http.StatusNotFound, "404 page not found", "/api/agent/"},
		{http.StatusBadGateway, "", "mirador-server tourne"},
		{http.StatusFound, "", "sans redirection"},
	}
	for _, c := range cas {
		b := nouveauBanc(t, func(w http.ResponseWriter, r *http.Request) {
			if c.code == http.StatusFound {
				http.Redirect(w, r, "https://ailleurs.invalid/", c.code)
				return
			}
			http.Error(w, c.msg, c.code)
		})
		etapes := Lancer(context.Background(), b.opts)
		e := etape(t, etapes, "Token")
		if e.Etat != Echec || !strings.Contains(e.Detail+e.Conseil, c.cherc) {
			t.Errorf("HTTP %d %q : %v %q → %q", c.code, c.msg, e.Etat, e.Detail, e.Conseil)
		}
		sortie, code := texte(etapes)
		if code != 1 || !strings.Contains(sortie, "bloqué à l'étape « Token »") {
			t.Errorf("HTTP %d : code %d\n%s", c.code, code, sortie)
		}
	}
}

func TestServeurOccupe(t *testing.T) {
	b := nouveauBanc(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "trop de requêtes", http.StatusTooManyRequests)
	})
	etapes := Lancer(context.Background(), b.opts)
	if e := etape(t, etapes, "Token"); e.Etat != Attention {
		t.Errorf("429 : %v", e.Etat)
	}
	if _, code := texte(etapes); code != 0 {
		t.Error("429 : ne bloque pas")
	}
}

func TestCertificatInconnu(t *testing.T) {
	b := nouveauBanc(t, nil)
	b.opts.Transport = &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}} // autorités du système
	etapes := Lancer(context.Background(), b.opts)
	e := etape(t, etapes, "TLS")
	if e.Etat != Echec || !strings.Contains(e.Conseil, "MIRADOR_CA") {
		t.Errorf("TLS : %v %q %q", e.Etat, e.Detail, e.Conseil)
	}
	// La suite est sautée, sauf le tampon.
	for _, e := range etapes {
		if e.Nom == "Token" || e.Nom == "Heure" {
			t.Errorf("%s testé après l'échec TLS", e.Nom)
		}
	}
}

func TestNomDuCertificat(t *testing.T) {
	// Le certificat de test porte « example.com » et 127.0.0.1, pas « localhost ».
	b := nouveauBanc(t, nil)
	_, p, _ := net.SplitHostPort(strings.TrimPrefix(b.srv.URL, "https://"))
	b.opts.Serveur = "https://localhost:" + p
	b.opts.Resoudre = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }
	e := etape(t, Lancer(context.Background(), b.opts), "TLS")
	if e.Etat != Echec || !strings.Contains(e.Detail, "localhost") || !strings.Contains(e.Detail, "example.com") {
		t.Errorf("TLS : %v %q", e.Etat, e.Detail)
	}
}

func TestDNS(t *testing.T) {
	o := Options{Serveur: "https://mirador.invalid", Delai: time.Second, Transport: direct(),
		Resoudre: func(context.Context, string) ([]string, error) {
			return nil, &net.DNSError{Err: "no such host", Name: "mirador.invalid", IsNotFound: true}
		}}
	etapes := Lancer(context.Background(), o)
	if e := etape(t, etapes, "DNS"); e.Etat != Echec || !strings.Contains(e.Detail, "nom inconnu") {
		t.Errorf("DNS : %v %q", e.Etat, e.Detail)
	}
	o.Resoudre = func(context.Context, string) ([]string, error) {
		return nil, &net.DNSError{Err: "timeout", IsTimeout: true}
	}
	if e := etape(t, Lancer(context.Background(), o), "DNS"); !strings.Contains(e.Detail, "ne répond pas") {
		t.Errorf("DNS muet : %q", e.Detail)
	}
}

func TestPortFerme(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	adresse := l.Addr().String()
	_ = l.Close() // plus rien n'écoute
	e := etape(t, Lancer(context.Background(), Options{Serveur: "https://" + adresse, Delai: time.Second, Transport: direct()}), "TCP")
	if e.Etat != Echec || !strings.Contains(e.Detail, "refusée") || !strings.Contains(e.Conseil, "rien n'écoute") {
		t.Errorf("TCP : %v %q %q", e.Etat, e.Detail, e.Conseil)
	}
}

func TestHeure(t *testing.T) {
	for _, c := range []struct {
		ecart time.Duration
		etat  Etat
	}{{5 * time.Second, OK}, {3 * time.Minute, Attention}, {-20 * time.Minute, Echec}} {
		b := nouveauBanc(t, nil)
		b.opts.Maintenant = func() time.Time { return time.Now().Add(c.ecart) }
		e := etape(t, Lancer(context.Background(), b.opts), "Heure")
		if e.Etat != c.etat {
			t.Errorf("écart %s : %v %q", c.ecart, e.Etat, e.Detail)
		}
		if c.ecart < 0 && !strings.Contains(e.Detail, "en retard") {
			t.Errorf("sens : %q", e.Detail)
		}
	}
}

func TestTokenAbsent(t *testing.T) {
	b := nouveauBanc(t, nil)
	b.opts.FichierToken = filepath.Join(t.TempDir(), "token")
	if e := etape(t, Lancer(context.Background(), b.opts), "Token"); e.Etat != Echec {
		t.Errorf("sans token : %v", e.Etat)
	}
	// Jeton d'enrôlement présent : premier démarrage, pas une panne.
	b.opts.FichierJeton = filepath.Join(t.TempDir(), "jeton")
	if err := os.WriteFile(b.opts.FichierJeton, []byte("jeton"), 0o600); err != nil {
		t.Fatal(err)
	}
	if e := etape(t, Lancer(context.Background(), b.opts), "Token"); e.Etat != Attention || !strings.Contains(e.Detail, "enrôlement") {
		t.Errorf("enrôlement : %v %q", e.Etat, e.Detail)
	}
}

func TestSansServeurMirador(t *testing.T) {
	b := nouveauBanc(t, nil)
	b.opts.URLMetriques, b.opts.Serveur = b.srv.URL+"/api/v1/write", ""
	etapes := Lancer(context.Background(), b.opts)
	if e := etape(t, etapes, "Token"); e.Etat != Saute {
		t.Errorf("token : %v", e.Etat)
	}
	if e := etape(t, etapes, "TLS"); e.Etat != OK {
		t.Errorf("TLS : %v", e.Etat)
	}
}

func TestProxy(t *testing.T) {
	// Faux proxy qui refuse le tunnel : l'échec est attribué au proxy.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "interdit", http.StatusForbidden)
	}))
	defer proxy.Close()
	b := nouveauBanc(t, nil)
	pu, _ := url.Parse(proxy.URL)
	pu.User = url.UserPassword("compte", "secret-du-proxy")
	b.opts.Transport.Proxy = http.ProxyURL(pu)
	etapes := Lancer(context.Background(), b.opts)
	sortie, code := texte(etapes)
	if strings.Contains(sortie, "secret-du-proxy") {
		t.Error("mot de passe du proxy affiché")
	}
	if code != 1 || !strings.Contains(sortie, "bloqué à l'étape « Proxy »") {
		t.Errorf("code %d\n%s", code, sortie)
	}
	if e := etape(t, etapes, "TLS"); e.Etat != Saute {
		t.Errorf("TLS direct testé malgré le proxy : %v", e.Etat)
	}
}

func TestTampon(t *testing.T) {
	d := t.TempDir()
	o := Options{Serveur: "https://x.invalid", DossierTampon: filepath.Join(d, "absent"), Delai: time.Second, Transport: direct(),
		Resoudre: func(context.Context, string) ([]string, error) { return nil, errors.New("non") }}
	if e := etape(t, Lancer(context.Background(), o), "Tampon"); e.Etat != OK {
		t.Errorf("absent : %v", e.Etat)
	}
	o.DossierTampon = d
	if err := os.MkdirAll(filepath.Join(d, "syslog"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, nom := range []string{"1.lot", "2.lot", "syslog/1.lot", "autre.tmp"} {
		if err := os.WriteFile(filepath.Join(d, nom), make([]byte, 2048), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vieux := time.Date(2026, 3, 4, 5, 6, 0, 0, time.Local)
	_ = os.Chtimes(filepath.Join(d, "2.lot"), vieux, vieux)
	e := etape(t, Lancer(context.Background(), o), "Tampon")
	if e.Etat != Attention || !strings.Contains(e.Detail, "3 lot(s)") || !strings.Contains(e.Detail, "6 Kio") || !strings.Contains(e.Detail, "04/03 05:06") {
		t.Errorf("tampon : %v %q", e.Etat, e.Detail)
	}
}

func TestNettoyer(t *testing.T) {
	if s := nettoyer("a\x1b[31mb\nc"); strings.ContainsAny(s, "\x1b\n") {
		t.Errorf("%q", s)
	}
	if s := nettoyer(strings.Repeat("é", 300)); len([]rune(s)) != 161 {
		t.Errorf("longueur %d", len([]rune(s)))
	}
}
