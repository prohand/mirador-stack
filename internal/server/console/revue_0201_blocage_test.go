// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	scriptblocage "mirador-stack/deploy/blocage"
)

// bancScript : le vrai script mirador-blocage et le vrai curl, avec de faux
// nft, id, sleep et systemctl. Tout est dans un dossier temporaire.
type bancScript struct {
	t *testing.T
	d string
}

func nouveauBancScript(t *testing.T) *bancScript {
	t.Helper()
	for _, outil := range []string{"sh", "curl"} {
		if _, err := exec.LookPath(outil); err != nil {
			t.Skip("pas de " + outil)
		}
	}
	b := &bancScript{t, t.TempDir()}
	s := string(scriptblocage.Script)
	for _, x := range [][2]string{
		{"FICHIER_URL=/etc/mirador-blocage.url", "FICHIER_URL=" + b.d + "/url"},
		{"BINAIRE=/usr/local/sbin/mirador-blocage", "BINAIRE=" + b.d + "/mirador-blocage"},
		{"UNITE=/etc/systemd/system/mirador-blocage", "UNITE=" + b.d + "/unite"},
	} {
		if !strings.Contains(s, x[0]) {
			t.Fatalf("%q absent du script", x[0])
		}
		s = strings.Replace(s, x[0], x[1], 1)
	}
	b.ecrire("script.sh", s)
	b.ecrire("bin/id", "#!/bin/sh\necho 0\n")
	b.ecrire("bin/sleep", "#!/bin/sh\nexit 0\n")
	b.ecrire("bin/systemctl", "#!/bin/sh\nexit 0\n")
	b.ecrire("bin/nft", "#!/bin/sh\n[ \"$1\" = -f ] && /bin/cp \"$2\" "+b.d+"/regles\nexit 0\n")
	return b
}

func (b *bancScript) ecrire(nom, texte string) {
	b.t.Helper()
	p := filepath.Join(b.d, nom)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(texte), 0o700); err != nil { // #nosec G306 -- scripts d'essai
		b.t.Fatal(err)
	}
}

func (b *bancScript) lire(nom string) string {
	x, _ := os.ReadFile(filepath.Join(b.d, nom))
	return string(x)
}

// lancer : le script, face au serveur srv (certificat d'essai accepté).
func (b *bancScript) lancer(srv *httptest.Server, script string, args ...string) (string, error) {
	b.t.Helper()
	b.ecrire("ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	cmd := exec.Command("sh", append([]string{filepath.Join(b.d, script)}, args...)...) // #nosec G204 -- script du projet
	cmd.Env = []string{"PATH=" + b.d + "/bin:" + os.Getenv("PATH"), "CURL_CA_BUNDLE=" + b.d + "/ca.pem"}
	sortie, err := cmd.CombinedOutput()
	return string(sortie), err
}

// Réponse vide d'un proxy (200 sans contenu, redirection vers une page de
// connexion) : le script vidait la table et se disait en succès. Il ne croit
// plus une liste vide que si mirador la confirme.
func TestScriptBlocageReponseVide(t *testing.T) {
	const avant = "table d'avant\n"
	for _, x := range []struct {
		nom     string
		reponse func(http.ResponseWriter)
		reussi  bool
		dit     string
		regles  string // morceau attendu ; vide : table d'avant gardée
	}{
		{"proxy : 200 vide", func(http.ResponseWriter) {}, false, "réponse vide, sans confirmation", ""},
		{"proxy : redirection vide", func(w http.ResponseWriter) {
			w.Header().Set("Location", "https://connexion.example/")
			w.WriteHeader(http.StatusFound)
		}, false, "réponse HTTP 302", ""},
		{"proxy : redirection avec une liste", func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusSeeOther)
			_, _ = w.Write([]byte("198.51.100.7\n"))
		}, false, "réponse HTTP 303", ""},
		{"204", func(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }, false, "réponse HTTP 204", ""},
		{"vide, mais annoncée pleine", func(w http.ResponseWriter) { w.Header().Set("X-Mirador-Blocage", "10") }, false, "réponse vide", ""},
		{"vide, confirmée par mirador", func(w http.ResponseWriter) { w.Header().Set("X-Mirador-Blocage", "0") }, true, "0 adresse(s)", "set v4"},
		{"ancien serveur, sans en-tête", func(w http.ResponseWriter) { _, _ = w.Write([]byte("198.51.100.7\n")) }, true, "1 adresse(s)", "198.51.100.7"},
	} {
		for _, http2 := range []bool{false, true} { // HTTP/2 : en-têtes en minuscules
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { x.reponse(w) }))
			srv.EnableHTTP2 = http2
			srv.StartTLS()
			b := nouveauBancScript(t)
			b.ecrire("url", srv.URL+"/blocklist/JETON.txt\n")
			b.ecrire("regles", avant)
			sortie, err := b.lancer(srv, "script.sh", "--appliquer")
			srv.Close()
			if (err == nil) != x.reussi || !strings.Contains(sortie, x.dit) {
				t.Errorf("%s (HTTP/2 : %v) : réussi %v\n%s", x.nom, http2, err == nil, sortie)
			}
			if r := b.lire("regles"); x.regles == "" && r != avant || !strings.Contains(r, x.regles) {
				t.Errorf("%s (HTTP/2 : %v) : règles %q", x.nom, http2, r)
			}
		}
	}
}

// Relancé depuis sa copie installée, pour changer d'adresse : « install »
// refusait (même fichier), après avoir déjà changé l'adresse.
func TestScriptBlocageRelanceInstalle(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("198.51.100.7\n"))
	}))
	defer srv.Close()
	b := nouveauBancScript(t)
	for i, script := range []string{"script.sh", "mirador-blocage", "script.sh"} {
		url := srv.URL + "/blocklist/JETON" + strings.Repeat("x", i) + ".txt"
		if sortie, err := b.lancer(srv, script, url); err != nil || !strings.Contains(sortie, "installé : relu toutes les 15 min") {
			t.Fatalf("%s : %v\n%s", script, err, sortie)
		}
		if b.lire("url") != url+"\n" || b.lire("mirador-blocage") != b.lire("script.sh") || !strings.Contains(b.lire("regles"), "198.51.100.7") {
			t.Errorf("%s : installation incomplète", script)
		}
	}
}

// Le serveur annonce le nombre de lignes dans un en-tête, rien dans la liste
// (OPNsense et les anciens scripts la lisent ligne à ligne), et le script
// livré accepte ses deux réponses, liste vide comprise.
func TestListeBlocageAnnoncee(t *testing.T) {
	b := nouveauBanc(t)
	r := blocageDefaut()
	r.Actif = true
	jeton, empreinte, err := nouveauJetonBlocage()
	if err != nil {
		t.Fatal(err)
	}
	r.Jeton = empreinte
	for _, x := range []struct {
		ips           []string
		corps, nombre string
	}{{nil, "", "0"}, {[]string{"45.0.0.1", "45.0.0.2"}, "45.0.0.1\n45.0.0.2\n", "2"}} {
		r.Ajouts = nil
		for _, ip := range x.ips {
			r.Ajouts = append(r.Ajouts, AjoutBlocage{IP: ip, Jusqu: b.h.maintenant().Add(time.Hour).Unix()})
		}
		if err := b.c.ecrireBlocage(t.Context(), r, "test", "test", "", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
		chemin := "/blocklist/" + jeton + ".txt"
		code, corps, entetes := b.get(b.client(), chemin)
		if code != http.StatusOK || corps != x.corps || entetes.Get("X-Mirador-Blocage") != x.nombre {
			t.Errorf("%d %q, en-tête %q", code, corps, entetes.Get("X-Mirador-Blocage"))
		}
		s := nouveauBancScript(t)
		s.ecrire("url", b.srv.URL+chemin+"\n")
		if sortie, err := s.lancer(b.srv, "script.sh", "--appliquer"); err != nil || !strings.Contains(sortie, x.nombre+" adresse(s)") {
			t.Errorf("script : %v\n%s", err, sortie)
		}
	}
}
