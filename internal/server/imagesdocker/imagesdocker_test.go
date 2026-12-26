// SPDX-License-Identifier: GPL-3.0-or-later

package imagesdocker

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

func TestDecouper(t *testing.T) {
	for image, attendu := range map[string]string{
		"nginx":                               "registry-1.docker.io library/nginx latest",
		"postgres:16.4":                       "registry-1.docker.io library/postgres 16.4",
		"grafana/grafana:12":                  "registry-1.docker.io grafana/grafana 12",
		"docker.io/library/redis:7":           "registry-1.docker.io library/redis 7",
		"ghcr.io/home-assistant/core:2026.12": "ghcr.io home-assistant/core 2026.12",
		"sha256:abc":                          "", "nginx@sha256:abc": "", "registre:5000/appli:1": "", "192.168.1.5/appli": "", "localhost/appli": "", "": "",
		"reg.lan:443/a": "", "ghcr.io/../x": "", "nginx:a b": "", "exemple.org/A": "",
	} {
		r, ok := Decouper(image)
		if vu := strings.TrimSpace(r.Registre + " " + r.Depot + " " + r.Etiquette); ok != (attendu != "") || ok && vu != attendu {
			t.Errorf("%s : %v %q", image, ok, vu)
		}
	}
}

type faux map[string][]alertes.Echantillon

func (f faux) Instant(_ context.Context, expr string, _ time.Time) ([]alertes.Echantillon, error) {
	return f[expr], nil
}

// registre : réponses fabriquées, une par adresse.
type registre struct {
	rep  map[string]string // « GET adresse » → « code|empreinte|corps »
	vues []string
}

func (r *registre) RoundTrip(q *http.Request) (*http.Response, error) {
	k := q.Method + " " + q.URL.String()
	r.vues = append(r.vues, k)
	h := http.Header{}
	if q.URL.Host == "registre.example" && q.Header.Get("Authorization") != "Bearer jeton" {
		h.Set("WWW-Authenticate", `Bearer realm="https://auth.example/token",service="registre.example",scope="x"`)
		return &http.Response{StatusCode: 401, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	v, ok := r.rep[k]
	if !ok {
		return &http.Response{StatusCode: 404, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	c := strings.SplitN(v, "|", 3)
	h.Set("Docker-Content-Digest", c[1])
	code := map[string]int{"200": 200, "429": 429, "500": 500}[c[0]]
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(c[2]))}, nil
}

func emp(c string) string { return "sha256:" + strings.Repeat(c, 64) }

func TestImages(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if _, err := base.Migrer(ctx, db, ""); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	ct := func(m, nom, image, id string) alertes.Echantillon {
		return alertes.Echantillon{Etiquettes: labels.FromStrings("instance", m, "name", nom, "image", image, "image_id", id), Valeur: 1}
	}
	uname := func(m, a string) alertes.Echantillon {
		return alertes.Echantillon{Etiquettes: labels.FromStrings("instance", m, "machine", a), Valeur: 1}
	}
	const base1 = "https://registre.example/v2/a/web/manifests/"
	l := faux{exprImages: {ct("m1", "web", "registre.example/a/web:1", emp("1")), ct("m2", "web", "registre.example/a/web:1", emp("9")), ct("m1", "perso", "perso:dev", emp("5"))},
		exprUname: {uname("m1", "x86_64"), uname("m2", "aarch64")}}
	r := &registre{rep: map[string]string{
		"GET https://auth.example/token?scope=repository%3Aa%2Fweb%3Apull&service=registre.example": `200||{"token":"jeton"}`,
		"HEAD " + base1 + "1": "200|" + emp("a") + "|",
		"GET " + base1 + "1": "200|" + emp("a") + `|{"manifests":[{"digest":"` + emp("b") + `","platform":{"architecture":"amd64","os":"linux"}},{"digest":"` + emp("c") +
			`","platform":{"architecture":"arm64","os":"linux"}},{"digest":"` + emp("d") + `","platform":{"architecture":"unknown","os":"unknown"}}]}`,
		"GET " + base1 + emp("b"): "200|" + emp("b") + `|{"config":{"digest":"` + emp("1") + `"}}`,
		"GET " + base1 + emp("c"): "200|" + emp("c") + `|{"config":{"digest":"` + emp("2") + `"}}`,
	}}
	s := &Suivi{DB: db, Lecteur: l, Journal: slog.New(slog.DiscardHandler), Client: &http.Client{Transport: r}}
	active := true
	tour := func(x time.Time) (map[string]Publiee, int) {
		t.Helper()
		r.vues = nil
		if err := s.Tour(ctx, x, func() bool { return active }); err != nil {
			t.Fatal(err)
		}
		m, err := Lire(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		return m, len(r.vues)
	}
	m, _ := tour(t0)
	p := m["registre.example/a/web:1"]
	cs, _ := Conteneurs(ctx, l, t0)
	if p.Erreur != "" || p.Etat(cs[0]) != AJour || p.Etat(cs[1]) != Ancienne || m["perso:dev"].Erreur != pasPubliee || m["perso:dev"].Etat(cs[2]) != Inconnu {
		t.Fatalf("%+v\n%v", m, r.vues)
	}
	// Docker range parfois l'empreinte de la liste ou du manifeste.
	for _, x := range []string{emp("a"), emp("b")} {
		if p.Etat(Conteneur{ID: x, Arch: "amd64"}) != AJour {
			t.Errorf("%s : pas à jour", x)
		}
	}
	if p.Etat(Conteneur{ID: emp("7"), Arch: "riscv64"}) != Inconnu {
		t.Error("architecture jamais lue : on n'en sait rien")
	}
	if _, n := tour(t0.Add(time.Hour)); n != 0 {
		t.Errorf("une heure après : %d demandes", n)
	}
	// Le lendemain, l'étiquette n'a pas bougé : une seule demande utile (et le jeton).
	if _, n := tour(t0.Add(25 * time.Hour)); n != 3 {
		t.Errorf("rien de neuf : %v", r.vues)
	}
	// Une panne garde la réponse d'avant.
	r.rep["HEAD "+base1+"1"] = "500||"
	if m, _ = tour(t0.Add(50 * time.Hour)); m["registre.example/a/web:1"].Erreur == "" || m["registre.example/a/web:1"].Etat(cs[1]) != Ancienne {
		t.Errorf("panne : %+v", m)
	}
	// Nouvelle version publiée : celui qui était à jour ne l'est plus.
	r.rep["HEAD "+base1+"1"] = "200|" + emp("e") + "|"
	r.rep["GET "+base1+"1"] = "200|" + emp("e") + `|{"config":{"digest":"` + emp("f") + `"}}`
	if m, _ = tour(t0.Add(60 * time.Hour)); m["registre.example/a/web:1"].Etat(cs[0]) != Ancienne {
		t.Errorf("nouvelle version : %+v", m)
	}
	// Plus de conteneur : oublié huit jours après, pas au premier trou.
	s.Lecteur = faux{}
	if m, _ = tour(t0.Add(61 * time.Hour)); len(m) != 2 {
		t.Errorf("coupure : %+v", m)
	}
	if m, _ = tour(t0.Add(400 * time.Hour)); len(m) != 0 {
		t.Errorf("oubli : %+v", m)
	}
	s.Lecteur, active = l, false
	if m, _ = tour(t0.Add(401 * time.Hour)); len(m) != 0 {
		t.Errorf("décoché pendant la lecture : %+v", m)
	}
}

// Un registre ne peut pas envoyer mirador chercher un jeton n'importe où.
func TestJetonRefuse(t *testing.T) {
	s := &Suivi{Client: &http.Client{Transport: &registre{}}}
	for _, d := range []string{"", `Basic realm="https://a.example"`, `Bearer realm="http://a.example/t"`, `Bearer realm="https://u:p@a.example/t"`, `Bearer realm="file:///etc/passwd"`} {
		if _, err := s.jeton(t.Context(), Reference{Registre: "x", Depot: "y"}, d); err == nil {
			t.Errorf("%q accepté", d)
		}
	}
}
