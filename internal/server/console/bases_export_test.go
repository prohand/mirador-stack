// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"
)

// SPEC § 430 : quelle sauvegarde est faite pour quelle base ?
func TestTrouverExport(t *testing.T) {
	hier := time.Date(2026, 12, 25, 2, 0, 0, 0, time.UTC)
	s := func(machine, nom string, fichier bool) sauvegardeConnue {
		x := sauvegardeConnue{machine: machine, texte: strings.ToLower(nom), export: exportBase{Nom: nom, Fin: hier}}
		if fichier {
			x.fichier = strings.ToLower(nom)
		}
		return x
	}
	connues := []sauvegardeConnue{
		s("srv", "pg_dumpall.timer", false), s("srv", "restic.timer", false), s("srv", "/srv/dumps/boutique.sql.gz", true),
		s("seul", "/srv/dumps/tout.sql.zst", true), s("mixte", "/srv/dumps/tout.sql.zst", true), s("mixte", "mongodump-nuit", false),
		s("autre", "mysqldump boutique", false), s("vieux", "/srv/backup/postgres/jour.tar", true), s("vieux", "photos.dump.txt", true),
	}
	pg := func(m string, noms ...string) baseAExporter { return baseAExporter{m, "PostgreSQL", noms} }
	my := func(m string, noms ...string) baseAExporter { return baseAExporter{m, "MariaDB", noms} }
	for _, x := range []struct {
		b        baseAExporter
		voisines []baseAExporter
		voulu    string
	}{
		{pg("srv", "app-db"), nil, "pg_dumpall.timer"},                       // pg_dumpall : toutes les bases
		{pg("srv", "app-db", "boutique"), nil, "/srv/dumps/boutique.sql.gz"}, // citée par son nom
		{my("srv", "boutique"), []baseAExporter{pg("srv", "app-db")}, "/srv/dumps/boutique.sql.gz"},
		{my("srv", "blog-db"), []baseAExporter{pg("srv", "boutique")}, ""}, // le fichier cite la voisine
		{pg("seul", "db"), nil, "/srv/dumps/tout.sql.zst"},                 // un seul moteur
		{pg("mixte", "db"), []baseAExporter{my("mixte", "x")}, ""},         // on ne sait pas laquelle
		{baseAExporter{"mixte", "MongoDB", nil}, nil, "mongodump-nuit"},
		{pg("autre", "boutique"), nil, ""}, // mysqldump n'exporte pas PostgreSQL
		{pg("vieux", "db"), nil, "/srv/backup/postgres/jour.tar"},
		{my("vieux", "db"), nil, ""},
		{pg("ailleurs", "app-db"), nil, ""},
	} {
		got := ""
		if e := trouverExport(x.b, x.voisines, connues); e != nil {
			got = e.Nom
		}
		if got != x.voulu {
			t.Errorf("%+v : %q, %q attendu", x.b, got, x.voulu)
		}
	}
	for texte, cite := range map[string]bool{"dump-boutique.sql": true, "boutiques.sql": false, "maboutique": false, "x boutiques boutique": true} {
		if contientNom(texte, "Boutique") != cite {
			t.Errorf("%q : %v", texte, !cite)
		}
	}
	if contientNom("postgres.sql", "postgres") || contientNom("db.sql", "db") {
		t.Error("nom trop courant")
	}
}

func TestCommandeExport(t *testing.T) {
	for moteur, mot := range map[string]string{"PostgreSQL": "pg_dumpall", "MariaDB": "mariadb-dump", "MySQL": "--single-transaction", "MongoDB": "mongodump"} {
		c := commandeExport("fr", "app_db.1", moteur)
		if !strings.Contains(c, mot) || !strings.Contains(c, "pipefail") || !strings.Contains(c, "umask 077") || !strings.Contains(c, fichierExport("app_db.1", moteur)) {
			t.Errorf("%s : %s", moteur, c)
		}
	}
	if commandeExport("fr", "x;reboot", "MySQL") != "" || commandeExport("fr", "", "MySQL") != "" || commandeExport("fr", "cache", "Redis") != "" {
		t.Error("commande de trop")
	}
	if n := (baseDocker{Nom: "app_db.1"}).NomExport(); n != "app-db-1" {
		t.Error(n)
	}
}
