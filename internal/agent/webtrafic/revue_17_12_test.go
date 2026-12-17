// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/agent/dockerlogs"
)

// Revue du 17/12 : un conteneur web renommé à chaque déploiement laissait
// sa source « docker:<nom> » pour toujours. Après 60 noms (maxSources),
// plus aucun conteneur nouveau n'était lu. Les sources des conteneurs qui
// ne tournent plus sont maintenant oubliées.
func TestConteneursDisparusOublies(t *testing.T) {
	var mu sync.Mutex
	enMarche := "" // nom du seul conteneur en marche
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		nom := enMarche
		mu.Unlock()
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"Id": strings.Repeat("a", 64), "Names": []string{"/" + nom}, "Image": "nginx:1.27",
		}})
	}))
	defer srv.Close()
	s, err := dockerlogs.NewSuiveur(srv.URL, func(time.Time, string, string, string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := Nouveau(Options{Racine: t.TempDir()})
	l.docker = s
	for i := range 2 * maxSources {
		nom := fmt.Sprintf("web-%d", i) // nouveau nom à chaque déploiement
		mu.Lock()
		enMarche = nom
		mu.Unlock()
		if !l.garderConteneur("nginx:1.27", nom) {
			t.Fatalf("déploiement %d : conteneur %s refusé (plus de place)", i, nom)
		}
		// Le temps passe : les anciens conteneurs ne sont plus vus par le
		// suiveur depuis longtemps (le conteneur en marche non plus, mais il
		// est dans la liste Docker : il reste).
		l.mu.Lock()
		for n := range l.vusDocker {
			l.vusDocker[n] = time.Now().Add(-2 * oubliDocker)
		}
		l.mu.Unlock()
		l.rechercher(context.Background())
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.sources) != 1 || len(l.vusDocker) != 1 || l.sources[genreDocker+":"+enMarche] == nil {
		t.Errorf("%d sources, %d noms gardés (attendu : le seul conteneur en marche)", len(l.sources), len(l.vusDocker))
	}
}

// Un conteneur absent de la liste mais vu récemment par le suiveur (il
// vient d'apparaître) n'est pas oublié.
func TestConteneurRecentGarde(t *testing.T) {
	l := Nouveau(Options{})
	if !l.garderConteneur("traefik:v3", "proxy") {
		t.Fatal("conteneur refusé")
	}
	l.mu.Lock()
	l.oublierConteneurs(map[string]bool{}, time.Now())
	garde := l.sources[genreDocker+":proxy"] != nil
	l.oublierConteneurs(map[string]bool{}, time.Now().Add(oubliDocker+time.Second))
	oublie := l.sources[genreDocker+":proxy"] == nil
	l.mu.Unlock()
	if !garde || !oublie {
		t.Errorf("gardé tout de suite : %v ; oublié après le délai : %v", garde, oublie)
	}
}

// pageTraefikSites : page de métriques Traefik, un routeur par site, requêtes
// 2xx cumulées.
func pageTraefikSites(sites map[string]int) string {
	var sb strings.Builder
	for nom, n := range sites {
		fmt.Fprintf(&sb, "traefik_router_requests_total{code=\"200\",method=\"GET\",protocol=\"http\",router=\"%s@docker\",service=\"s@docker\"} %d\n", nom, n)
	}
	return sb.String()
}

// Revue du 17/12 : quand le classement des sites change, « autres » ne
// baisse pas (un site nommé le reste, un site nouveau au-delà de 50 va
// dans « autres ») : pas de fausse remise à zéro côté serveur.
func TestRepliAutresMonotone(t *testing.T) {
	sites := map[string]int{}
	for i := range MaxSites + 1 {
		sites[fmt.Sprintf("s%02d", i)] = 1000 - i // s50 : le plus petit, dans « autres »
	}
	nommes := map[string]bool{}
	lire := func() map[string]float64 {
		t.Helper()
		out, err := lireMetriquesWeb(strings.NewReader(pageTraefikSites(sites)), "traefik", nommes)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]float64{}
		for _, s := range out {
			m[s.site] = s.requetes[0] // classe 2xx
		}
		return m
	}
	avant := lire()
	if avant[SiteAutres] != 950 {
		t.Fatalf("première lecture : autres = %v", avant[SiteAutres])
	}
	// s50 devient le plus gros, et un site nouveau arrive.
	sites["s50"] = 5000
	sites["nouveau"] = 9000
	apres := lire()
	if apres[SiteAutres] < avant[SiteAutres] {
		t.Errorf("« autres » a baissé : %v → %v", avant[SiteAutres], apres[SiteAutres])
	}
	if _, ok := apres["s49"]; !ok {
		t.Error("s49, nommé à la première lecture, est passé dans « autres »")
	}
	if _, ok := apres["s50"]; ok {
		t.Error("s50 a quitté « autres »")
	}
	if apres[SiteAutres] != 5000+9000 || len(apres) != MaxSites+1 {
		t.Errorf("autres = %v, %d séries (attendu 14000, %d)", apres[SiteAutres], len(apres), MaxSites+1)
	}
}
