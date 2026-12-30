// SPDX-License-Identifier: GPL-3.0-or-later

package imagesdocker

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// registreFixe : ce que répondrait le registre.
type registreFixe struct {
	corps []byte
	defi  string // non vide : demande d'abord un jeton
}

func (r registreFixe) RoundTrip(q *http.Request) (*http.Response, error) {
	code := 200
	if r.defi != "" && strings.Contains(q.URL.Path, "/manifests/") && q.Header.Get("Authorization") == "" {
		code = 401
	}
	return &http.Response{StatusCode: code, Header: http.Header{"Www-Authenticate": {r.defi}, "Docker-Content-Digest": {string(r.corps[:min(len(r.corps), 71)])}},
		Body: io.NopCloser(bytes.NewReader(r.corps)), Request: q}, nil
}

// FuzzRegistre : réponse abîmée ou piégée d'un registre d'images (SPEC
// § 554). Seules de vraies empreintes sont gardées.
func FuzzRegistre(f *testing.F) {
	e := "sha256:" + strings.Repeat("a", 64)
	f.Add([]byte(`{"manifests":[{"digest":"`+e+`","platform":{"architecture":"amd64","os":"linux"}},{"digest":"../../x","platform":{"architecture":"amd64","os":"linux"}},null]}`), "")
	f.Add([]byte(`{"config":{"digest":"`+e+`"},"token":"x"}`), `Bearer realm="https://auth.example/token",service="r"`)
	f.Add([]byte(`{"token":"x\ny"}`), `Bearer realm="https://a:b@auth.example/"`)
	f.Fuzz(func(t *testing.T, b []byte, defi string) {
		s := &Suivi{Client: &http.Client{Transport: registreFixe{b, defi}}}
		p, err := s.publiee(t.Context(), "ghcr.io/a/b:1", Publiee{}, []string{"amd64", "arm64"})
		if err != nil {
			return
		}
		for _, c := range p.Connues {
			if !reEmpreinte.MatchString(c) {
				t.Fatalf("empreinte gardée : %q", c)
			}
		}
		if len(p.Connues) > 20 || len(p.Archs) > 2 {
			t.Fatalf("trop : %+v", p)
		}
		if _, err := json.Marshal(p); err != nil {
			t.Fatal(err)
		}
	})
}

// FuzzDecouper : un nom d'image donné par une machine. Il sert à écrire une
// adresse : registre, dépôt et étiquette ne peuvent pas en sortir.
func FuzzDecouper(f *testing.F) {
	for _, s := range []string{"nginx", "ghcr.io/a/b:1", "localhost:5000/x", "a.b/../c", "a@sha256:0", "10.0.0.1/x", "a.b/x:y?z"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, image string) {
		if r, ok := Decouper(image); ok && (strings.ContainsAny(r.Registre+r.Depot+r.Etiquette, "?#@\\ %:") || strings.Contains(r.Depot+"/", "../") || !strings.Contains(r.Registre, ".")) {
			t.Fatalf("%q : %+v", image, r)
		}
	})
}
