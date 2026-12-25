// SPDX-License-Identifier: GPL-3.0-or-later

package diagnostic

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// N° 59 : le TLS est vérifié sur l'adresse qui a répondu en TCP, pas sur la
// première du nom (souvent une IPv6 sans route).
func TestRevue2512TLSAdresseQuiRepond(t *testing.T) {
	b := nouveauBanc(t, nil)
	u, _ := url.Parse(b.srv.URL)
	b.opts.Serveur = "https://example.com:" + u.Port() // nom du certificat de test
	b.opts.Resoudre = func(context.Context, string) ([]string, error) {
		return []string{"127.0.0.9", "127.0.0.1"}, nil // rien n'écoute sur la première
	}
	b.opts.FichierToken = filepath.Join(t.TempDir(), "absent")
	etapes := Lancer(context.Background(), b.opts)
	if e := etape(t, etapes, "TCP"); e.Etat != OK || !strings.Contains(e.Detail, "127.0.0.1") {
		t.Fatalf("TCP : %+v", e)
	}
	if e := etape(t, etapes, "TLS"); e.Etat != OK {
		t.Errorf("TLS : %+v", e)
	}
}

// N° 59 : un 503 du reverse proxy n'est pas « serveur occupé ».
func TestRevue2512Reponse503(t *testing.T) {
	for _, texte := range []string{"", "no available server", "<html><body><h1>503 Service Unavailable</h1>", "Service Unavailable"} {
		if e := etapeReponse(http.StatusServiceUnavailable, texte, ""); e.Etat != Echec || !strings.Contains(e.Detail, "reverse proxy") {
			t.Errorf("%q : %+v", texte, e)
		}
	}
	// Tous les textes 503 du serveur aux agents sont reconnus (lus dans son code).
	re := regexp.MustCompile(`http\.StatusServiceUnavailable, "([^"]+)"`)
	n := 0
	for _, motif := range []string{"flotte/*.go", "ingestion/*.go"} {
		fichiers, _ := filepath.Glob(filepath.Join("../../server", motif))
		for _, f := range fichiers {
			brut, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range re.FindAllStringSubmatch(string(brut), -1) {
				n++
				if e := etapeReponse(http.StatusServiceUnavailable, m[1], ""); e.Etat != Attention {
					t.Errorf("%s : « %s » non reconnu", f, m[1])
				}
			}
		}
	}
	if n < 10 {
		t.Errorf("%d textes trouvés dans le serveur", n)
	}
}
