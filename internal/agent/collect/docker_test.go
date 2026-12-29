// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// Réponses d'exemple de l'API Docker (champs réels, abrégés). Le conteneur
// « web » a une variable d'environnement secrète : elle ne doit jamais
// ressortir dans les métriques.
var reponsesDocker = map[string]string{
	"/containers/json": `[
	  {"Id":"aaaaaaaaaaaaaaaa","Names":["/web"],"State":"running","Labels":{"com.docker.compose.project":"site",
	   "com.docker.compose.service":"web","com.docker.compose.depends_on":"base:service_started:false,cache:service_healthy:true"},
	   "Ports":[{"IP":"0.0.0.0","PrivatePort":8443,"PublicPort":443,"Type":"tcp"},{"IP":"::","PrivatePort":8443,"PublicPort":443,"Type":"tcp"},{"PrivatePort":9000,"Type":"tcp"}]},
	  {"Id":"bbbbbbbbbbbbbbbb","Names":["/sauvegarde"],"State":"exited","Labels":{}},
	  {"Id":"cccccccccccccccc","Names":["/base"],"State":"exited","Labels":{"com.docker.compose.project":"site","com.docker.compose.service":"base"}},
	  {"Id":"dddddddddddddddd","Names":["/hote"],"State":"running","Labels":{}},
	  {"Id":"eeeeeeeeeeeeeeee","Names":["/isole"],"State":"running","Labels":{}},
	  {"Id":"ffffffffffffffff","Names":["/partage"],"State":"running","Labels":{}}
	]`,
	"/containers/aaaaaaaaaaaaaaaa/json": `{"RestartCount":2,"HostConfig":{"RestartPolicy":{"Name":"unless-stopped"},"NetworkMode":"site_default"},
	  "Config":{"Env":["MOT_DE_PASSE=secret-ne-pas-envoyer"]},
	  "State":{"Pid":4321,"OOMKilled":false,"StartedAt":"2026-11-10T08:15:30.123456789Z","Health":{"Status":"unhealthy","FailingStreak":4,
	    "Log":[{"ExitCode":0,"Output":"ok"},{"ExitCode":1,"Output":"\ncurl: (7) Failed to connect password=hunter2\nsecond"}]}}}`,
	"/containers/bbbbbbbbbbbbbbbb/json": `{"RestartCount":0,"HostConfig":{"RestartPolicy":{"Name":""}},"State":{"OOMKilled":false,
	  "StartedAt":"2026-11-20T03:00:00Z","FinishedAt":"2026-11-20T03:12:00Z","ExitCode":2}}`,
	"/containers/cccccccccccccccc/json": `{"RestartCount":5,"HostConfig":{"RestartPolicy":{"Name":"always"}},"State":{"OOMKilled":true,"Health":{"Status":"starting"}}}`,
	// Réseau « bridge » à deux interfaces : le trafic est la somme des deux.
	"/containers/aaaaaaaaaaaaaaaa/stats": `{"cpu_stats":{"cpu_usage":{"total_usage":12500000000}},
	  "memory_stats":{"usage":104857600,"limit":536870912,"stats":{"inactive_file":20971520}},
	  "networks":{"eth0":{"rx_bytes":1000,"rx_packets":10,"tx_bytes":2000,"tx_packets":20},
	              "eth1":{"rx_bytes":300,"rx_packets":3,"tx_bytes":400,"tx_packets":4}}}`,
	// Mode réseau « host » : Docker n'envoie pas « networks ».
	"/containers/dddddddddddddddd/json":  `{"RestartCount":0,"HostConfig":{"RestartPolicy":{"Name":"always"},"NetworkMode":"host"},"State":{"StartedAt":"2026-11-10T08:00:00Z"}}`,
	"/containers/dddddddddddddddd/stats": `{"cpu_stats":{"cpu_usage":{"total_usage":1000000000}},"memory_stats":{"usage":1048576}}`,
	// Mode « none » : par précaution, rien non plus si Docker envoyait
	// quand même une interface (boucle locale).
	"/containers/eeeeeeeeeeeeeeee/json":  `{"RestartCount":0,"HostConfig":{"RestartPolicy":{"Name":"always"},"NetworkMode":"none"},"State":{"StartedAt":"2026-11-10T08:00:00Z"}}`,
	"/containers/eeeeeeeeeeeeeeee/stats": `{"cpu_stats":{"cpu_usage":{"total_usage":1000000000}},"memory_stats":{"usage":1048576},"networks":{"lo":{"rx_bytes":5,"tx_bytes":5}}}`,
	// Mode « container:<autre> » : réseau d'un autre conteneur, déjà compté
	// chez lui ; rien ici (sinon compté deux fois).
	"/containers/ffffffffffffffff/json":  `{"RestartCount":0,"HostConfig":{"RestartPolicy":{"Name":"always"},"NetworkMode":"container:aaaaaaaaaaaaaaaa"},"State":{"StartedAt":"2026-11-10T08:00:00Z"}}`,
	"/containers/ffffffffffffffff/stats": `{"cpu_stats":{"cpu_usage":{"total_usage":1000000000}},"memory_stats":{"usage":1048576},"networks":{"eth0":{"rx_bytes":1000,"tx_bytes":2000}}}`,
}

func serveurDocker(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("méthode %s interdite : l'agent ne doit que lire", r.Method)
		}
		corps, ok := reponsesDocker[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(corps))
	}))
}

func TestDocker(t *testing.T) {
	srv := serveurDocker(t)
	defer srv.Close()
	d, err := NewDocker(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	d.Masquer = func(s string) string { return strings.ReplaceAll(s, "hunter2", "***") }
	if d.EnMarche() != nil {
		t.Error("conteneurs en marche avant le premier relevé")
	}
	p := collecter(t, d)
	// Direct de la page Conteneurs (SPEC § 526) : ceux en marche seulement.
	marche := map[string]int{}
	for _, c := range d.EnMarche() {
		marche[c.Nom] = c.PID
	}
	if marche["web"] != 4321 || marche["base"] != 0 || len(marche) != 4 {
		t.Errorf("en marche : %v", d.EnMarche())
	}
	verifier(t, p, map[string]float64{
		"node_docker_up": 1,
		// /version refusé par le proxy : Docker par défaut (SPEC § 214.10).
		"mirador_conteneurs_moteur_info|moteur=docker|version=": 1,
		// SPEC § 123 : port publié (doublon IPv6 réuni, port non publié
		// ignoré), code de sortie des arrêtés, sortie du test de santé
		// (première ligne non vide, masquée).
		"node_docker_container_port|name=web|project=site|public=443|prive=8443|proto=tcp":                               1,
		"node_docker_container_risk|name=web|project=site|risk=port|detail=443:8443/tcp":                                 1,
		"node_docker_container_exit_code|name=sauvegarde|project=":                                                       2,
		"node_docker_container_exit_code|name=base|project=site":                                                         0,
		"node_docker_container_health_failing_streak|name=web|project=site":                                              4,
		"node_docker_container_health_info|name=web|project=site|sortie=curl: (7) Failed to connect password=***|code=1": 1,
		"node_docker_container_running|name=web|project=site|state=running|restart_policy=unless-stopped":                1,
		"node_docker_container_running|name=sauvegarde|project=|state=exited|restart_policy=no":                          0,
		"node_docker_container_running|name=base|project=site|state=exited|restart_policy=always":                        0,
		"node_docker_container_restart_count|name=base|project=site":                                                     5,
		"node_docker_container_oom_killed|name=base|project=site":                                                        1,
		"node_docker_container_healthy|name=web|project=site":                                                            0,
		"node_docker_container_cpu_seconds_total|name=web|project=site":                                                  12.5,
		"node_docker_container_memory_bytes|name=web|project=site":                                                       (100 - 20) << 20,
		"node_docker_container_memory_limit_bytes|name=web|project=site":                                                 512 << 20,
		"node_docker_container_started_timestamp_seconds|name=web|project=site":                                          1794298530,
		// Trafic réseau : somme de eth0 et eth1, mêmes étiquettes que les
		// autres séries du conteneur.
		"node_docker_container_network_receive_bytes_total|name=web|project=site":  1300,
		"node_docker_container_network_transmit_bytes_total|name=web|project=site": 2400,
		// Les conteneurs « host » et « none » sont bien relevés (CPU).
		"node_docker_container_cpu_seconds_total|name=hote|project=":  1,
		"node_docker_container_cpu_seconds_total|name=isole|project=": 1,
		// Service Compose et dépendances triées (SPEC § 220).
		"node_docker_container_compose_info|name=web|project=site|service=web|depends_on=base,cache": 1,
		"node_docker_container_compose_info|name=base|project=site|service=base|depends_on=":         1,
		// Conteneur ponctuel arrêté (sauvegarde) : tâche planifiée (SPEC § 80).
		"mirador_tache_code|source=docker|tache=sauvegarde":                  2,
		"mirador_tache_fin_timestamp_seconds|source=docker|tache=sauvegarde": 1795144320,
	})
	for k := range p {
		if strings.Contains(k, "tache=base") || strings.Contains(k, "tache=web") {
			t.Errorf("conteneur permanent pris pour une tâche : %s", k)
		}
	}
	// Réseau de l'hôte (« host ») ou aucun réseau (« none ») : aucune série
	// de trafic (le serveur affiche « réseau de l'hôte »).
	for k := range p {
		if strings.HasPrefix(k, "node_docker_container_network_") &&
			(strings.Contains(k, "name=hote|") || strings.Contains(k, "name=isole|") || strings.Contains(k, "name=partage|")) {
			t.Errorf("trafic émis pour un conteneur sans réseau propre : %s", k)
		}
	}
	// Conteneur arrêté, ou date absente : pas de série « démarré depuis ».
	for k := range p {
		if strings.HasPrefix(k, "node_docker_container_started_timestamp_seconds|name=base") {
			t.Errorf("conteneur arrêté : %s", k)
		}
	}
	for k := range p {
		if strings.Contains(k, "secret") || strings.Contains(k, "MOT_DE_PASSE") || strings.Contains(k, "hunter2") || strings.Contains(k, "port|name=web|project=site|public=0") {
			t.Fatalf("une variable d'environnement a fuité : %s", k)
		}
		// « starting » n'est ni sain ni malade : pas de série.
		if strings.HasPrefix(k, "node_docker_container_healthy|name=base") {
			t.Errorf("healthcheck « starting » ne doit pas produire de série : %s", k)
		}
	}
}

func TestDockerInjoignable(t *testing.T) {
	d, err := NewDocker("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	b := metrics.NewBatch(4, nil)
	b.Reset(0)
	if err := d.Collecter(b); err == nil {
		t.Error("une erreur était attendue")
	}
	if b.Len() != 1 || b.Samples[0].Name != "node_docker_up" || b.Samples[0].Value != 0 {
		t.Errorf("node_docker_up=0 attendu, obtenu %+v", b.Samples)
	}
}

func TestDockerSocketUnix(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "docker.sock")
	l, err := net.Listen("unix", chemin)
	if err != nil {
		t.Skip("socket Unix indisponible :", err)
	}
	srv := httptest.NewUnstartedServer(serveurDocker(t).Config.Handler)
	srv.Listener = l
	srv.Start()
	defer srv.Close()
	d, err := NewDocker("unix://" + chemin)
	if err != nil {
		t.Fatal(err)
	}
	if p := collecter(t, d); p["node_docker_up"] != 1 {
		t.Error("lecture par socket Unix en échec")
	}
}

// Podman derrière le même proxy (API compatible Docker) : reconnu par
// GET /version, relu au plus une fois par heure (SPEC § 214.10).
func TestPodman(t *testing.T) {
	versions := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			versions++
			_, _ = w.Write([]byte(`{"Platform":{"Name":"linux/amd64/debian-12"},"Components":[{"Name":"Podman Engine","Version":"4.3.1"}],"Version":"4.3.1","ApiVersion":"1.41"}`))
		case "/containers/json":
			_, _ = w.Write([]byte(`[{"Id":"aaaaaaaaaaaaaaaa","Names":["/web"],"State":"exited","Labels":{}}]`))
		case "/containers/aaaaaaaaaaaaaaaa/json":
			_, _ = w.Write([]byte(`{"RestartCount":0,"HostConfig":{"RestartPolicy":{"Name":"always"}},"State":{"ExitCode":0}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d, err := NewDocker(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	p := collecter(t, d)
	verifier(t, p, map[string]float64{
		"mirador_conteneurs_moteur_info|moteur=podman|version=4.3.1":                         1,
		"node_docker_container_running|name=web|project=|state=exited|restart_policy=always": 0,
	})
	_ = collecter(t, d)
	if versions != 1 {
		t.Errorf("/version lu %d fois (1 attendu par heure)", versions)
	}
}

// TestDependancesCompose : label « depends_on » de Compose (SPEC § 220).
func TestDependancesCompose(t *testing.T) {
	cas := map[string]string{
		"":                               "",
		"crowdsec:service_started:false": "crowdsec",
		"redis:service_healthy:true,db:x:y,redis": "db,redis",
		"ma base:service_started:false":           "!", // nom invalide : illisible
		"a,,b":                                    "!",
		strings.Repeat("s,", 21) + "s":            "!", // trop de dépendances
	}
	for v, attendu := range cas {
		if r := dependancesCompose(v); r != attendu {
			t.Errorf("%q : %q, attendu %q", v, r, attendu)
		}
	}
}
