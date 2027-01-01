// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// routeVue : une adresse de l'interface, lue dans le code.
type routeVue struct {
	methode, chemin string
	admin           bool // enveloppée dans c.admin
}

// routesDuCode : toutes les adresses déclarées dans ce dossier. Une page
// ajoutée plus tard est donc essayée sans rien changer ici.
func routesDuCode(t *testing.T) []routeVue {
	t.Helper()
	fichiers, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var code strings.Builder
	for _, f := range fichiers {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		code.Write(b)
	}
	constantes := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)\b(chemin\w+)\s*=\s*"(/[^"]*)"`).FindAllStringSubmatch(code.String(), -1) {
		constantes[m[1]] = m[2]
	}
	var l []routeVue
	for _, m := range regexp.MustCompile(`HandleFunc\("([A-Z]+) ([^"]*)"(?:\s*\+\s*(\w+))?(?:\s*\+\s*"([^"]*)")?,\s*(.*)`).FindAllStringSubmatch(code.String(), -1) {
		chemin := m[2]
		if m[3] != "" {
			v, ok := constantes[m[3]]
			if !ok {
				t.Fatalf("constante inconnue : %s", m[3])
			}
			chemin += v + m[4]
		}
		chemin = regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(chemin, "1")
		l = append(l, routeVue{m[1], chemin, strings.HasPrefix(m[5], "c.admin(")})
	}
	return l
}

// Sans session, toute adresse mène à la connexion ou est refusée (SPEC
// § 435). Les seules exceptions sont les pages de connexion.
func TestRoutesSansSession(t *testing.T) {
	b := nouveauBanc(t)
	b.premierAdmin("admin", mdpAdmin)
	routes := routesDuCode(t)
	if len(routes) < 200 {
		t.Fatalf("%d adresses lues dans le code : lecture à revoir", len(routes))
	}
	publiques := map[string]bool{"/login": true, "/logout": true, "/first-admin": true}
	inconnu := b.client()
	for _, r := range routes {
		if publiques[r.chemin] || strings.HasPrefix(r.chemin, "/login/") {
			continue
		}
		q, err := http.NewRequest(r.methode, b.srv.URL+r.chemin, strings.NewReader(""))
		if err != nil {
			t.Fatal(err)
		}
		if r.methode == http.MethodPost {
			q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rep, err := inconnu.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		_ = rep.Body.Close()
		vers := rep.Header.Get("Location")
		switch {
		case rep.StatusCode == http.StatusUnauthorized, rep.StatusCode == http.StatusForbidden:
		case rep.StatusCode == http.StatusSeeOther && strings.HasPrefix(vers, "/login"):
		case rep.StatusCode == http.StatusMovedPermanently && strings.HasPrefix(vers, "/applications"): // ancien nom de la page
		default:
			t.Errorf("%s %s sans session : %d %q", r.methode, r.chemin, rep.StatusCode, vers)
		}
	}
}

// Un compte lecture n'ouvre aucune adresse d'administration, et les seules
// écritures qu'il peut faire concernent son propre compte (SPEC § 435).
func TestRoutesCompteLecture(t *testing.T) {
	b := nouveauBanc(t)
	b.premierAdmin("admin", mdpAdmin)
	lea := b.connecterLecture(t)
	jeton := b.csrf(lea, "/account")
	permises := map[string]bool{"/admin-mode/exit": true, "/logs/searches": true, "/web-traffic/requests/searches": true, "/settings/agents/masking": true, "/confirm": true, "/logout": true}
	for _, r := range routesDuCode(t) {
		if !r.admin {
			if r.methode == http.MethodPost && !permises[r.chemin] && !strings.HasPrefix(r.chemin, "/account/") &&
				!strings.HasPrefix(r.chemin, "/login") && r.chemin != "/first-admin" {
				t.Errorf("POST %s ouvert à un compte lecture : à vérifier, puis à ajouter ici", r.chemin)
			}
			continue
		}
		var code int
		if r.methode == http.MethodPost {
			code, _, _ = b.post(lea, r.chemin, url.Values{"csrf": {jeton}})
		} else {
			code, _, _ = b.get(lea, r.chemin)
		}
		if code != http.StatusForbidden {
			t.Errorf("%s %s par un compte lecture : %d, attendu 403", r.methode, r.chemin, code)
		}
	}
}
