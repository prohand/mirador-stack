// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// N° 25 : une vraie page est triée par nom de série : la durée vient avant
// « requests_total ». Les deux comptent les mêmes requêtes.
func TestRevue2512RequetesUneFois(t *testing.T) {
	const traefik = `traefik_router_request_duration_seconds_count{code="200",method="GET",router="cloud@docker"} 600
traefik_router_request_duration_seconds_count{code="404",method="GET",router="cloud@docker"} 7
traefik_router_requests_total{code="200",method="GET",router="cloud@docker"} 600
traefik_router_requests_total{code="404",method="GET",router="cloud@docker"} 7
`
	_, sites := lirePageTexte(t, traefik, "traefik")
	if len(sites) != 1 || sites[0].requetes != [len(classes)]float64{600, 0, 7} {
		t.Errorf("Traefik : %+v", sites)
	}
	// Caddy : « requests_total » sans code, la durée le donne.
	const caddy = `caddy_http_request_duration_seconds_count{code="200",handler="subroute",host="a.exemple.fr",server="srv0"} 90
caddy_http_request_duration_seconds_count{code="502",handler="subroute",host="a.exemple.fr",server="srv0"} 10
caddy_http_requests_total{handler="subroute",host="a.exemple.fr",server="srv0"} 100
`
	_, sites = lirePageTexte(t, caddy, "caddy")
	if len(sites) != 1 || sites[0].requetes != [len(classes)]float64{90, 0, 0, 10} {
		t.Errorf("Caddy : %+v", sites)
	}
	// Une seule des deux séries : elle sert.
	_, sites = lirePageTexte(t, `caddy_http_requests_total{handler="subroute",server="srv0"} 5`+"\n", "caddy")
	if len(sites) != 1 || total(&accumul{siteRepli: sites[0]}) != 5 {
		t.Errorf("Caddy sans durée : %+v", sites)
	}
}

// N° 58 : au-delà de 60 journaux, ceux déjà suivis le restent (avant, tous
// étaient fermés puis rouverts, avec environ 30 s de lignes perdues).
func TestRevue2512PlusDe60Journaux(t *testing.T) {
	racine := t.TempDir()
	dossier := filepath.Join(racine, "var/log/nginx")
	if err := os.MkdirAll(dossier, 0o755); err != nil {
		t.Fatal(err)
	}
	creer := func(nom string) string {
		c := filepath.Join(dossier, nom)
		if err := os.WriteFile(c, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return c
	}
	premier := ""
	for i := range maxSources {
		c := creer(fmt.Sprintf("m%02d-access.log", i))
		if i == 0 {
			premier = c
		}
	}
	l := Nouveau(Options{Racine: racine})
	l.rechercher(context.Background())
	if len(l.fichiers) != maxSources {
		t.Fatalf("%d fichiers suivis", len(l.fichiers))
	}
	avant := map[*suiviFichier]bool{}
	for _, f := range l.fichiers {
		avant[f] = true
	}
	creer("a-access.log") // le 61e, premier dans l'ordre alphabétique
	l.rechercher(context.Background())
	if len(l.fichiers) != maxSources {
		t.Fatalf("%d fichiers suivis après le 61e, attendu %d", len(l.fichiers), maxSources)
	}
	for _, f := range l.fichiers {
		if !avant[f] {
			t.Fatalf("%s rouvert", f.chemin)
		}
	}
	// Une place libérée sert tout de suite au nouveau.
	if err := os.Remove(premier); err != nil {
		t.Fatal(err)
	}
	l.rechercher(context.Background())
	if l.fichiers[genreFichier+":"+filepath.Join(dossier, "a-access.log")] == nil {
		t.Error("place libérée non reprise")
	}
}
