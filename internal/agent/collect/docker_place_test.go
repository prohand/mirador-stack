// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	idA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	idB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	idC = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	idD = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
)

// SPEC § 496 : images et volumes sans conteneur, une lecture par heure, ce
// qui est parti envoyé une fois à 0, relais qui refuse.
func TestDockerPlace(t *testing.T) {
	var appels []string
	reponses := map[string]string{
		"/version":                          `{"Version":"29.1","ApiVersion":"1.52"}`,
		"/containers/json":                  `[{"Id":"0123456789abcdef","Names":["/web"],"State":"exited","Image":"nginx","ImageID":"` + idA + `"}]`,
		"/containers/0123456789abcdef/json": `{}`,
		"/v1.44/system/df": `{"Images":[
		  {"Id":"` + idA + `","RepoTags":["nginx:1"],"Size":1000,"SharedSize":0,"Containers":1},
		  {"Id":"` + idB + `","RepoTags":["app:2"],"Size":900,"SharedSize":200,"Containers":0,"Created":1767225600},
		  {"Id":"` + idC + `","RepoTags":null,"Size":800,"SharedSize":-1,"Containers":0},
		  {"Id":"` + idD + `","RepoTags":["nginx:latest"],"Size":700,"SharedSize":0,"Containers":0}],
		  "BuildCache":[{"Size":50},{"Size":60,"InUse":true},{"Size":70,"Shared":true}]}`,
		"/volumes": `{"Volumes":[{"Name":"vieux","CreatedAt":"2026-01-02T03:04:05Z","Labels":{"com.docker.compose.project":"site"},
		  "Options":{"o":"username=x,password=secret-ne-pas-envoyer"}}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("méthode %s", r.Method)
		}
		appels = append(appels, r.URL.RequestURI())
		corps, ok := reponses[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(corps))
	}))
	defer srv.Close()
	d, err := NewDocker(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	p := collecter(t, d)
	verifier(t, p, map[string]float64{
		"mirador_docker_place|genre=images":                                              4,
		"mirador_docker_place|genre=images_octets":                                       3200,
		"mirador_docker_place|genre=images_inutiles":                                     2,
		"mirador_docker_place|genre=images_inutiles_octets":                              1500,
		"mirador_docker_place|genre=cache_octets":                                        50,
		"mirador_docker_place|genre=volumes_inutiles":                                    1,
		"mirador_docker_image_inutile_octets|id=" + idB + "|image=app:2|cree=2026-01-01": 700,
		"mirador_docker_image_inutile_octets|id=" + idC + "|image=|cree=":                800,
		"mirador_docker_volume_inutile|volume=vieux|projet=site|cree=2026-01-02":         1,
		"mirador_docker_place_refusee":                                                   0,
	})
	for k := range p {
		if strings.Contains(k, "secret") || strings.Contains(k, "inutile_octets|id="+idD) {
			t.Errorf("en trop : %s", k)
		}
	}
	tout := strings.Join(appels, " ")
	if !strings.Contains(tout, "/v1.44/system/df?type=image&type=build-cache") {
		t.Errorf("appels : %s", tout)
	}

	// Dans l'heure : rien n'est relu.
	appels = nil
	if p = collecter(t, d); strings.Contains(strings.Join(appels, " "), "/volumes") || len(p) == 0 {
		t.Errorf("relu trop tôt : %v", appels)
	}
	// Une heure après, le ménage est fait : envoyés une fois à 0.
	reponses["/v1.44/system/df"], reponses["/volumes"] = `{"Images":[]}`, `{"Volumes":[]}`
	d.place.lu = time.Now().Add(-pasPlace)
	verifier(t, collecter(t, d), map[string]float64{
		"mirador_docker_place|genre=images_inutiles":                                     0,
		"mirador_docker_image_inutile_octets|id=" + idB + "|image=app:2|cree=2026-01-01": 0,
		"mirador_docker_volume_inutile|volume=vieux|projet=site|cree=2026-01-02":         0,
	})
	// Image refaite : l'ancienne perd son nom, la nouvelle le prend. L'ancien
	// couple (identifiant, nom) repasse à 0.
	reponses["/v1.44/system/df"] = `{"Images":[{"Id":"` + idB + `","RepoTags":["app:2"],"Size":9,"Containers":0}]}`
	d.place.lu = time.Now().Add(-pasPlace)
	collecter(t, d)
	reponses["/v1.44/system/df"] = `{"Images":[{"Id":"` + idB + `","RepoTags":null,"Size":9,"Containers":0},{"Id":"` + idC + `","RepoTags":["app:2"],"Size":9,"Containers":1}]}`
	d.place.lu = time.Now().Add(-pasPlace)
	verifier(t, collecter(t, d), map[string]float64{
		"mirador_docker_image_inutile_octets|id=" + idB + "|image=app:2|cree=": 0,
		"mirador_docker_image_inutile_octets|id=" + idB + "|image=|cree=":      9,
	})
	// Relais d'avant : tout est refusé, les conteneurs sont toujours lus.
	delete(reponses, "/v1.44/system/df")
	delete(reponses, "/volumes")
	d.place.lu = time.Now().Add(-pasPlace)
	p = collecter(t, d)
	verifier(t, p, map[string]float64{"mirador_docker_place_refusee": 1, "node_docker_up": 1})
	if _, la := p["mirador_docker_place|genre=images"]; la {
		t.Error("place inventée")
	}
}

// Moteur ancien ou Podman : jamais « /system/df », qui mesurerait les volumes.
func TestVersionPlace(t *testing.T) {
	for v, veut := range map[string]string{"1.41": "", "1.42": "/v1.42", "1.44": "/v1.44", "1.52": "/v1.44", "": "", "2.0": "", "1.x": "", "1.44/../x": ""} {
		if g := versionPlace(v); g != veut {
			t.Errorf("%q : %q, %q attendu", v, g, veut)
		}
	}
}

// SPEC § 503 : Docker met longtemps à répondre. La collecte n'attend pas, et
// prend la réponse à un tour suivant.
func TestDockerPlaceLente(t *testing.T) {
	bloque := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/system/df"):
			<-bloque
			_, _ = w.Write([]byte(`{"Images":[]}`))
		case r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"Version":"29.1","ApiVersion":"1.52"}`))
		case r.URL.Path == "/volumes":
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()
	d, err := NewDocker(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	p := collecter(t, d)
	if _, la := p["mirador_docker_place|genre=images"]; la || p["node_docker_up"] != 1 || time.Since(t0) > attentePlace+3*time.Second {
		t.Errorf("après %s : %v", time.Since(t0), p)
	}
	close(bloque)
	verifier(t, collecter(t, d), map[string]float64{"mirador_docker_place|genre=images": 0, "mirador_docker_place|genre=volumes_inutiles": 0})
}
