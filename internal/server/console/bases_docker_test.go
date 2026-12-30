// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/finsupport"
)

func TestVersionImage(t *testing.T) {
	for image, voulu := range map[string]string{
		"postgres:16-alpine": "16", "postgres:16.4": "16.4", "postgres": "", "postgres:latest": "", "registre.lan:5000/postgres": "",
		"mariadb:10.11.6-jammy": "10.11.6", "mysql:8.0@sha256:12": "8.0", "tensorchord/pgvecto-rs:pg16-v0.2.0": "16", "tensorchord/pgvecto-rs:v0.2.0": "",
		"timescale/timescaledb:2.17.2-pg15": "15", "timescale/timescaledb:2.17.2": "", "ghcr.io/immich-app/postgres:14-vectorchord0.4.3-pgvectors0.2.0": "14",
		"postgis/postgis:16-3.4": "16", "sha256:0123": "",
	} {
		if got := versionImage(image); got != voulu {
			t.Errorf("%s : %q, voulu %q", image, got, voulu)
		}
	}
	for v, voulu := range map[[2]string]string{{"PostgreSQL", "13.9"}: "2025-11-13", {"PostgreSQL", "16"}: "2028-11-09", {"PostgreSQL", "9.6.24"}: "2021-11-11",
		{"MariaDB", "10.11.6"}: "2028-02-16", {"MySQL", "8.0"}: "2026-04-30", {"MySQL", "8"}: "", {"MariaDB", ""}: "", {"", "16"}: ""} {
		got := ""
		if d := finsupport.Base(v[0], v[1]); !d.IsZero() {
			got = d.Format(time.DateOnly)
		}
		if got != voulu {
			t.Errorf("%v : %q, voulu %q", v, got, voulu)
		}
	}
}

// Le bloc à coller : jamais une commande glissée par le nom d'un conteneur
// ou d'un réseau.
func TestScriptBase(t *testing.T) {
	for _, x := range []struct {
		nom, reseau, moteur string
		permis              bool
		contient            string
	}{
		{"boutique-db", "boutique_default", "PostgreSQL", true, "--network boutique_default "},
		{"blog.db_1", "bridge", "MariaDB", true, "docker network connect mirador-bases $BASE"},
		{"db", "x_default", "MySQL", true, "--mysqld.address=$BASE:3306"},
		{"cache", "x_default", "Redis", true, "REDIS_ADDR=redis://$BASE:6379"}, {"cache", "x_default", "Valkey", true, "VALKEYCLI_AUTH"},
		{"db", "x_default", "MongoDB", true, "clusterMonitor"}, {"db;x", "a", "MongoDB", false, ""}, {"db", "$(x)", "Redis", false, ""},
		{"db;curl x|sh", "a", "MySQL", false, ""}, {"db", "a\nreboot", "MySQL", false, ""}, {"$(id)", "a", "PostgreSQL", false, ""},
		{"-v", "a", "PostgreSQL", false, ""}, {"db", "", "PostgreSQL", false, ""}, {"db", "host", "PostgreSQL", false, ""},
		{"db", "container:abc", "PostgreSQL", false, ""}, {"", "a", "PostgreSQL", false, ""},
	} {
		s, non := scriptBase("fr", baseDocker{Nom: x.nom, Reseau: x.reseau, Moteur: x.moteur})
		if (s != "") != x.permis || (non == "") != x.permis || !strings.Contains(s, x.contient) {
			t.Errorf("%q %q : %q %q", x.nom, x.reseau, s, non)
		}
	}
	// Essai à la main sur un vrai Docker : écrit les blocs dans ce dossier.
	if d := os.Getenv("BLOCS_BASES"); d != "" {
		for _, b := range []baseDocker{{Nom: "boutique-db", Reseau: "boutique_interne", Moteur: "PostgreSQL"}, {Nom: "blog-db", Reseau: "blog_default", Moteur: "MariaDB"},
			{Nom: "vieille-base", Reseau: "bridge", Moteur: "PostgreSQL"}, {Nom: "mysql-db", Reseau: "blog_default", Moteur: "MySQL"},
			{Nom: "cache", Reseau: "banc", Moteur: "Redis"}, {Nom: "vk", Reseau: "banc", Moteur: "Valkey"}, {Nom: "vk2", Reseau: "banc", Moteur: "Valkey"},
			{Nom: "mongo1", Reseau: "banc", Moteur: "MongoDB"}, {Nom: "mongo-sans", Reseau: "banc", Moteur: "MongoDB"}} {
			s, _ := scriptBase("fr", b)
			if err := os.WriteFile(d+"/"+b.Nom+".sh", []byte(s+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPageBasesDocker(t *testing.T) {
	b, serie := bancMesures(t, "hote1", "hote2")
	t0 := b.h.maintenant()
	poser := func(ilya time.Duration, v float64, etq ...string) {
		b.h.avancer(t0.Add(-ilya).Sub(b.h.maintenant()))
		serie(v, etq...)
	}
	info := func(ilya time.Duration, machine, nom, moteur, image, reseau, exporteur string) {
		poser(ilya, 1, "__name__", "node_docker_container_database_info", "instance", machine, "job", "node", "name", nom, "project", "", "engine", moteur,
			"image", image, "network", reseau, "exporter", exporteur)
	}
	taille := func(ilya time.Duration, datname string, v float64) {
		poser(ilya, v, "__name__", "pg_database_size_bytes", "instance", "hote1", "job", "docker/app-db", "datname", datname)
	}
	taille(7*24*time.Hour, "app", 3e9)
	taille(24*time.Hour, "app", 4e9)
	taille(24*time.Hour, "petite", 1e6)
	info(3*time.Minute, "hote1", "app-db", "postgres", "postgres:13", "app_default", "") // juste avant d'être suivie
	info(0, "hote1", "app-db", "postgres", "postgres:13", "app_default", "mirador-app-db")
	info(0, "hote1", "blog-db", "mariadb", "mariadb:11.4", "blog_default", "")
	info(0, "hote2", "muette-db", "mysql", "mysql:8.0.36", "m_default", "exp")
	info(0, "hote2", "x;reboot", "mysql", "mysql:8.4", "m_default", "")
	for nom, v := range map[string]float64{"pg_up": 1, "pg_settings_max_connections": 100} {
		poser(0, v, "__name__", nom, "instance", "hote1", "job", "docker/app-db")
	}
	poser(0, 1, "__name__", "pg_static", "instance", "hote1", "job", "docker/app-db", "short_version", "13.9.0")
	poser(0, 5, "__name__", "pg_stat_database_numbackends", "instance", "hote1", "job", "docker/app-db", "datname", "app")
	poser(0, float64(t0.Unix()), "__name__", "mirador_releve_erreur", "instance", "hote2", "job", "docker/muette-db", "motif", "refuse")
	taille(0, "app", 9e9)
	taille(0, "petite", 2e6)
	taille(0, "template0", 7e6)

	b.c.noterBases(t.Context(), b.h.maintenant())
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminBases)
	pageContient(t, corps, []string{
		`</span><a href="/containers/hote1/app-db" class="lien-nom">app-db</a></h2>`, `<a href="/containers/hote1/app-db">Conteneur</a>`, "Versions sans correctifs", "correctifs jusqu&#39;au 13/11/2025", "Machines sans sauvegarde connue", "2 base(s)",
		"Taille de chaque base", "+ 5,6 Go en 7 jours", "container=app-db",
		"pas encore suivies (3)", "BASE=blog-db", "--network blog_default", "exporteur pas encore lu", "nom du conteneur illisible",
	}, []string{"BASE=app-db", "x;reboot</b> <pre", "template0"})
	if strings.Contains(corps, "BASE=x") {
		t.Error("nom de conteneur dangereux dans le bloc à coller")
	}
	if got := strings.Join(b.c.basesFinies(t.Context(), b.h.maintenant()), " | "); got != "app-db (hote1, PostgreSQL 13.9) | muette-db (hote2, MySQL 8.0.36)" {
		t.Errorf("sans correctifs : %s", got)
	}
	for _, r := range alertes.ReglesMirador() {
		if r.Nom != "BaseGrossitVite" {
			continue
		}
		ech, err := b.c.instant(t.Context(), r.Expr, b.h.maintenant())
		if err != nil || len(ech) != 1 || ech[0].Etiquettes.Get("datname") != "app" || ech[0].Valeur != 5e9 {
			t.Errorf("BaseGrossitVite : %v (%v)", ech, err)
		}
	}
	if !b.c.baseDuConteneur(t.Context(), "hote1", "blog-db", b.h.maintenant()) ||
		b.c.baseDuConteneur(t.Context(), "hote1", "autre", b.h.maintenant()) {
		t.Error("lien depuis la fiche du conteneur")
	}
}
