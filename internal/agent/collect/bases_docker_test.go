// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

func TestImagesDeBases(t *testing.T) {
	for image, voulu := range map[string]string{
		"postgres:16-alpine": "postgres", "docker.io/library/mariadb": "mariadb", "mysql:8.4@sha256:abc": "mysql",
		"ghcr.io/immich-app/postgres:14-vectorchord0.4.3": "postgres", "registre.lan:5000/percona/percona-server:8.0": "mysql",
		"postgis/postgis:16-3.4": "postgres", "timescale/timescaledb-ha:pg16": "postgres",
		"dpage/pgadmin4": "", "prodrigestivill/postgres-backup-local": "", "phpmyadmin": "", "nginx": "", "": "",
		"sha256:0123": "", "quay.io/prometheuscommunity/postgres-exporter": "exp postgres", "prom/mysqld-exporter:v0.21.0": "exp mysql",
		"wrouesnel/postgres_exporter": "exp postgres", "prom/node-exporter": "",
		"redis:7.2-alpine": "redis", "redis/redis-stack-server:latest": "redis", "valkey/valkey:8-alpine": "valkey", "docker.io/bitnami/valkey:8.0": "valkey",
		"mongo:7": "mongodb", "mongodb/mongodb-community-server:8.0-ubi9": "mongodb", "mongo-express": "", "redis/redisinsight": "", "rediscommander/redis-commander": "",
		"oliver006/redis_exporter:v1.62.0-alpine": "exp redis", "bitnami/redis-exporter": "exp redis", "percona/mongodb_exporter:0.44": "exp mongodb",
	} {
		got := moteurDe(image)
		if f := exporteurDe(image); f != nil {
			got += "exp " + f.moteur
		}
		if got != voulu {
			t.Errorf("%q : %q, voulu %q", image, got, voulu)
		}
	}
}

// Qui lit quoi : étiquette, projet Compose, réseau commun ; dans le doute,
// l'exporteur garde son nom.
func TestRelierBases(t *testing.T) {
	base := func(nom, moteur, projet string, reseaux ...string) conteneurBase {
		return conteneurBase{id: "id-" + nom, nom: nom, moteur: moteur, projet: projet, marche: true, reseaux: reseaux, adresses: []string{"10.0.0.9"}}
	}
	exp := func(nom, projet, etiquette string, f *familleBase, reseaux ...string) conteneurBase {
		return conteneurBase{nom: nom, projet: projet, etiquette: etiquette, famille: f, marche: true, reseaux: reseaux, adresses: []string{"10.0.0.2"}}
	}
	arrete := exp("exp-arrete", "", "a", famillePostgres)
	arrete.marche = false
	hote := exp("exp-hote", "", "h", familleMySQL)
	hote.mode = "host"
	partage := exp("exp-partage", "", "p", famillePostgres)
	partage.mode, partage.adresses = "container:id-a", nil
	publie := exp("exp-publie", "", "u", famillePostgres)
	publie.adresses, publie.publies = nil, []string{"127.0.0.1:9187"}
	l := []conteneurBase{
		base("a", "postgres", "p1", "r1"), base("b", "mariadb", "p1", "r1"), base("c", "postgres", "p2", "r2"), base("d", "postgres", "p2", "r2"),
		base("e", "mysql", "", "r3"),
		exp("exp-a", "p1", "", famillePostgres, "r1"), exp("exp-b", "p1", "", familleMySQL, "r1"),
		exp("exp-doute", "p2", "", famillePostgres, "r2"), exp("exp-d", "p2", "d", famillePostgres, "r2"),
		exp("exp-e", "", "", familleMySQL, "r3"), exp("exp-a2", "p1", "", famillePostgres, "r1"), exp("exp-non", "p1", "non", famillePostgres, "r1"),
		arrete, hote, partage, publie,
		base("cache", "valkey", "p1", "r1"), base("docs", "mongodb", "p1", "r1"), exp("exp-cache", "p1", "", familleRedis, "r1"), exp("exp-docs", "p1", "", familleMongo, "r1"),
	}
	cibles, exporteurs := relierBases(l)
	var got []string
	for _, c := range cibles {
		got = append(got, c.job+"="+strings.Join(c.adresses, "+"))
	}
	voulu := "docker/a=10.0.0.2:9187 docker/b=10.0.0.2:9104 docker/exp-doute=10.0.0.2:9187 docker/d=10.0.0.2:9187 docker/e=10.0.0.2:9104 " +
		"docker/exp-a2=10.0.0.2:9187 docker/h=127.0.0.1:9104 docker/p=10.0.0.9:9187 docker/u=127.0.0.1:9187 docker/cache=10.0.0.2:9121 docker/docs=10.0.0.2:9216"
	if s := strings.Join(got, " "); s != voulu {
		t.Errorf("cibles :\n%s\n%s", s, voulu)
	}
	if exporteurs["a"] != "exp-a" || exporteurs["d"] != "exp-d" || exporteurs["c"] != "" {
		t.Errorf("exporteurs : %v", exporteurs)
	}
}

// Du relevé Docker aux séries envoyées, avec un faux Docker et un faux
// exporteur (joint par son port publié).
func TestBasesDockerDeBoutEnBout(t *testing.T) {
	panne := false
	exp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if panne {
			w.Header().Set("Location", "http://203.0.113.1/")
			w.WriteHeader(http.StatusFound)
			return
		}
		fmt.Fprint(w, "pg_up 1\npg_database_size_bytes{datname=\"boutique\",job=\"x\"} 42\ngo_goroutines 9\npg_stat_activity_max_tx_duration{application_name=\"app\",backend_type=\"client\",datname=\"boutique\",server=\"db:5432\",state=\"idle in transaction\",usename=\"u\",wait_event=\"ClientRead\",wait_event_type=\"Client\"} 7200\nup 1\nmirador_faux 1\n")
	}))
	defer exp.Close()
	port := exp.URL[strings.LastIndexByte(exp.URL, ':')+1:]
	const secret = "motdepasse-a-ne-pas-envoyer"
	docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/containers/json"):
			fmt.Fprint(w, `[{"Id":"1","Names":["/db"],"State":"running","Image":"sha256:ff"},{"Id":"2","Names":["/exp"],"State":"running","Image":"x",
				"Labels":{"mirador.base":"db"},"Ports":[{"IP":"0.0.0.0","PrivatePort":9187,"PublicPort":`+port+`,"Type":"tcp"}]}]`)
		case r.URL.Path == "/containers/1/json":
			fmt.Fprint(w, `{"Config":{"Image":"postgres:16","Env":["POSTGRES_PASSWORD=`+secret+`"]},"NetworkSettings":{"Networks":{"bridge":{},"app":{"IPAddress":"172.18.0.2"}}}}`)
		case r.URL.Path == "/containers/2/json":
			fmt.Fprint(w, `{"Config":{"Image":"prometheuscommunity/postgres-exporter","Env":["DATA_SOURCE_PASS=`+secret+`"]}}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer docker.Close()
	d, err := NewDocker(docker.URL)
	if err != nil {
		t.Fatal(err)
	}
	d.Bases = NouvellesBasesDocker(nil)
	texte := func() string {
		b := metrics.NewBatch(64, nil)
		if err := d.Collecter(b); err != nil {
			t.Fatal(err)
		}
		d.Bases.passe(t.Context())
		if err := d.Bases.Collecter(b); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range b.Samples {
			out = append(out, fmt.Sprint(s.Name, s.Labels[:s.N], s.Value))
		}
		return strings.Join(out, "\n")
	}
	s := texte()
	for _, v := range []string{"node_docker_container_database_info[{name db} {project } {engine postgres} {image postgres:16} {network app} {exporter exp}] 1",
		"pg_up[{job docker/db}] 1", "pg_database_size_bytes[{datname boutique} {exported_job x} {job docker/db}] 42", "\nup[{job docker/db}] 1",
		// Huit étiquettes : le serveur laisse sa place à « job » (SPEC § 468).
		"pg_stat_activity_max_tx_duration[{application_name app} {backend_type client} {datname boutique} {state idle in transaction} {usename u} {wait_event ClientRead} {wait_event_type Client} {job docker/db}] 7200"} {
		if !strings.Contains(s, v) {
			t.Errorf("absent : %s\n%s", v, s)
		}
	}
	for _, v := range []string{secret, "go_goroutines", "mirador_faux"} {
		if strings.Contains(s, v) {
			t.Errorf("de trop : %s", v)
		}
	}
	// Déjà envoyé : rien deux fois.
	b := metrics.NewBatch(1, nil)
	if _ = d.Bases.Collecter(b); len(b.Samples) != 0 {
		t.Errorf("envoyé deux fois : %v", b.Samples)
	}
	// Redirection vers Internet : pas suivie, dite illisible.
	panne = true
	if s = texte(); !strings.Contains(s, "\nup[{job docker/db}] 0") || strings.Contains(s, "pg_up") || !strings.Contains(s, "mirador_releve_erreur[{motif http} {job docker/db}]") {
		t.Errorf("panne :\n%s", s)
	}
}

func TestControleBase(t *testing.T) {
	for a, permis := range map[string]bool{"172.18.0.2:9187": true, "127.0.0.1:9187": true, "[fd00::2]:9187": true, "203.0.113.1:9187": false, "169.254.169.254:80": false, "0.0.0.0:80": false} {
		if (controleBase("tcp", a, nil) == nil) != permis {
			t.Errorf("%s : permis attendu %v", a, permis)
		}
	}
}

func FuzzNoterBase(f *testing.F) {
	f.Add("postgres:16", "x", "bridge", "10.0.0.1")
	f.Fuzz(func(t *testing.T, image, nom, mode, ip string) {
		var det conteneurDetail
		det.Config.Image, det.HostConfig.NetworkMode = image, mode
		l := noterBase(nil, nom, conteneurListe{ID: "1", State: "running"}, det)
		l = noterBase(l, nom+"e", conteneurListe{ID: "2", State: "running"}, det)
		cibles, exporteurs := relierBases(l)
		ajouterBases(metrics.NewBatch(4, nil), l, exporteurs)
		if len(cibles) > 2 {
			t.Fatal(cibles)
		}
	})
}

// Essai à la main sur un vrai Docker : DOCKER_ESSAI=http://127.0.0.1:2375.
func TestBasesDockerReel(t *testing.T) {
	adresse := os.Getenv("DOCKER_ESSAI")
	if adresse == "" {
		t.Skip("DOCKER_ESSAI absent")
	}
	d, err := NewDocker(adresse)
	if err != nil {
		t.Fatal(err)
	}
	d.Bases = NouvellesBasesDocker(nil)
	ctx, fin := context.WithCancel(t.Context())
	defer fin()
	go d.Bases.Tourner(ctx)
	b := metrics.NewBatch(64, nil)
	if err := d.Collecter(b); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	_ = d.Bases.Collecter(b)
	par := map[string]int{}
	for _, s := range b.Samples {
		if i := slices.IndexFunc(s.Labels[:s.N], func(l metrics.Label) bool { return l.Name == "job" }); i >= 0 {
			par[s.Labels[i].Value]++
		}
		if s.Name == "node_docker_container_database_info" || strings.HasSuffix(s.Name, "_up") || s.Name == "up" || s.Name == "mirador_releve_erreur" {
			t.Log(s.Name, s.Labels[:s.N], s.Value)
		}
	}
	t.Log(par)
}

// Coût de la plus grosse page : mongodb_exporter en donne près d'un mégaoctet.
// Page réelle à donner par MONGO_PAGE.
func BenchmarkLectureMongo(b *testing.B) {
	page, err := os.ReadFile(os.Getenv("MONGO_PAGE"))
	if err != nil {
		b.Skip("MONGO_PAGE absent")
	}
	exp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(page) }))
	defer exp.Close()
	x := NouvellesBasesDocker(nil)
	b.ReportAllocs()
	for b.Loop() {
		if err := x.lireUne(b.Context(), exp.URL, familleMongo, metrics.NewBatch(64, nil)); err != nil {
			b.Fatal(err)
		}
	}
}

// Coût d'une lecture (pages réelles : testdata du serveur).
func BenchmarkLectureBase(b *testing.B) {
	page, err := os.ReadFile("../../server/console/testdata/bases/mariadb.txt")
	if err != nil {
		b.Skip(err)
	}
	exp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(page) }))
	defer exp.Close()
	x := NouvellesBasesDocker(nil)
	b.ReportAllocs()
	for b.Loop() {
		if err := x.lireUne(b.Context(), exp.URL, familleMySQL, metrics.NewBatch(64, nil)); err != nil {
			b.Fatal(err)
		}
	}
}
