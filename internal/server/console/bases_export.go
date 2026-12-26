// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/taches"
)

// Export propre à chaque base (SPEC § 430). La copie d'une machine entière
// prend les fichiers d'une base en pleine écriture : elle repart le plus
// souvent, comme après une coupure de courant, mais sans garantie, et il faut
// tout restaurer pour une seule table. mirador cherche donc, parmi les
// sauvegardes qu'il connaît déjà, celle qui est faite pour la base. Rien n'est
// demandé à la machine.

// exportBase : la sauvegarde trouvée pour une base.
type exportBase struct {
	Nom    string
	Fin    time.Time
	Classe string // pastille
	Texte  string // déjà traduit
	// Conteneur : un conteneur d'export tourne à côté ; mirador ne sait pas si
	// l'export réussit.
	Conteneur bool
}

// outilsExport : ce qui, dans le nom d'une tâche ou d'un fichier, dit de
// quelle sorte de base il s'agit.
var outilsExport = map[string]*regexp.Regexp{
	"PostgreSQL": regexp.MustCompile(`pg_?dump|pg[-_]?back|pg_basebackup|postgres(ql)?[-_ /.]?(backup|dump|sauvegarde)|(backup|dump|sauvegarde|export)[-_ /.]?(postgres|pg\b)|barman|wal-g|\.pgdump\b`),
	"MySQL":      regexp.MustCompile(`mysql_?dump|mariadb-dump|mariabackup|xtrabackup|mydumper|(mysql|mariadb)[-_ /.]?(backup|dump|sauvegarde)|(backup|dump|sauvegarde|export)[-_ /.]?(mysql|mariadb)`),
	"MongoDB":    regexp.MustCompile(`mongo_?dump|mongo(db)?[-_ /.]?(backup|dump|sauvegarde)|(backup|dump|sauvegarde|export)[-_ /.]?mongo`),
	"Redis":      regexp.MustCompile(`\.rdb\b|(redis|valkey)[-_ /.]?(backup|dump|sauvegarde)|(backup|dump|sauvegarde|export)[-_ /.]?(redis|valkey)`),
}

var (
	// reFichierSQL : fichier d'export, sans dire de quelle base SQL.
	reFichierSQL = regexp.MustCompile(`\.(sql|dump)(\.(gz|xz|zst|bz2|zip|lz4|gpg|age))*$`)
	// reImageExport : images qui ne servent qu'à exporter des bases.
	reImageExport = regexp.MustCompile(`(postgres|pg|mysql|mariadb|mongo(db)?|db|database)[-_]?(backup|dump)|databasus|postgresus|pgbackweb`)
	// nomsTropCourants : ne désignent aucune base en particulier.
	nomsTropCourants = map[string]bool{"postgres": true, "postgresql": true, "mysql": true, "mariadb": true, "mongo": true, "mongodb": true,
		"redis": true, "valkey": true, "database": true, "base": true, "main": true, "docker": true, "admin": true, "test": true, "data": true}
)

func familleExport(moteur string) string {
	switch moteur {
	case "MariaDB":
		return "MySQL"
	case "Valkey":
		return "Redis"
	}
	return moteur
}

// sauvegardeConnue : une sauvegarde, réduite à ce qui sert ici.
type sauvegardeConnue struct {
	machine, texte string // texte : nom, outil et destination, en minuscules
	fichier        string // chemin d'un fichier contrôlé
	export         exportBase
}

// sauvegardesConnues : suivies, contrôles de fichiers, et tâches vues par les
// agents mais pas suivies.
func sauvegardesConnues(q *req, lignes []ligneSauv, det map[string]*taches.Detectee) (out []sauvegardeConnue) {
	suivies := map[string]bool{}
	for _, l := range lignes {
		texte := l.Nom + " " + l.Outil + " " + l.Sous
		if l.Tache != nil {
			suivies[l.Tache.T.Cle] = true
			texte += " " + l.Tache.T.Nom
		}
		s := sauvegardeConnue{machine: l.Machine, texte: strings.ToLower(texte), export: exportBase{Nom: l.Nom, Fin: l.Fin, Classe: l.EtatClasse, Texte: l.EtatTexte}}
		if l.Tache == nil {
			s.fichier = strings.ToLower(l.Nom)
		}
		out = append(out, s)
	}
	for cle, d := range det {
		if suivies[cle] {
			continue
		}
		x := exportBase{Nom: d.Affiche(), Fin: d.Releve.Fin, Classe: "ok", Texte: q.T("réussie")}
		switch {
		case d.Releve.Fin.IsZero():
			x.Classe, x.Texte = "inconnu", q.T("jamais vue finie")
		case d.Releve.Code != 0:
			x.Classe, x.Texte = "erreur", q.T("en échec")
		}
		out = append(out, sauvegardeConnue{machine: d.Machine, texte: strings.ToLower(d.Nom), export: x})
	}
	return out
}

// contientNom : ce texte cite-t-il ce nom, en entier ?
func contientNom(texte, nom string) bool {
	nom = strings.ToLower(nom)
	if len(nom) < 4 || nomsTropCourants[nom] {
		return false
	}
	for reste := texte; ; {
		i := strings.Index(reste, nom)
		if i < 0 {
			return false
		}
		avant, apres := i == 0 || !alphaNum(reste[i-1]), i+len(nom) == len(reste) || !alphaNum(reste[i+len(nom)])
		if avant && apres {
			return true
		}
		reste = reste[i+len(nom):]
	}
}

func alphaNum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

// baseAExporter : ce qu'on sait d'une base pour retrouver son export.
type baseAExporter struct {
	machine, moteur string
	noms            []string // conteneur, bases du serveur
}

// trouverExport : la meilleure sauvegarde pour cette base ; voisines : les
// autres bases de la même machine. Une sauvegarde qui cite une voisine n'est
// pas pour celle-ci. nil : rien de connu.
func trouverExport(b baseAExporter, voisines []baseAExporter, connues []sauvegardeConnue) *exportBase {
	famille := familleExport(b.moteur)
	cite := func(texte string, noms []string) bool {
		return slices.ContainsFunc(noms, func(n string) bool { return contientNom(texte, n) })
	}
	var meilleur *exportBase
	rang := 0
	for i := range connues {
		s := &connues[i]
		if !strings.EqualFold(s.machine, b.machine) {
			continue
		}
		outil, autre := outilsExport[famille].MatchString(s.texte), false
		for f, re := range outilsExport {
			autre = autre || f != famille && re.MatchString(s.texte)
		}
		sql := (famille == "PostgreSQL" || famille == "MySQL") && reFichierSQL.MatchString(s.fichier)
		if !outil && (autre || !sql) {
			continue
		}
		r := 1
		if cite(s.texte, b.noms) {
			r = 2
		} else if slices.ContainsFunc(voisines, func(v baseAExporter) bool { return cite(s.texte, v.noms) }) ||
			!outil && plusieursSQL(voisines, famille) {
			continue // pour une autre base ; ou « backup.sql », et deux moteurs SQL ici
		}
		if r > rang || r == rang && s.export.Fin.After(meilleur.Fin) {
			meilleur, rang = &s.export, r
		}
	}
	return meilleur
}

func plusieursSQL(voisines []baseAExporter, famille string) bool {
	for _, v := range voisines {
		if f := familleExport(v.moteur); f != famille && (f == "PostgreSQL" || f == "MySQL") {
			return true
		}
	}
	return false
}

// Texte de la commande d'export à recopier (base sous Docker) : elle écrit
// dans /var/backups et lit le mot de passe dans le conteneur. « umask 077 » :
// l'export contient toutes les données.
func commandeExport(l i18n.Langue, nom, moteur string) string {
	if !reNomDocker.MatchString(nom) {
		return ""
	}
	dans := ""
	ext := "sql.gz"
	switch familleExport(moteur) {
	case "PostgreSQL":
		dans = `exec pg_dumpall -U "${POSTGRES_USER:-postgres}"`
	case "MySQL":
		dans = `MYSQL_PWD="${MARIADB_ROOT_PASSWORD:-${MYSQL_ROOT_PASSWORD:-$(cat "${MARIADB_ROOT_PASSWORD_FILE:-${MYSQL_ROOT_PASSWORD_FILE:-/dev/null}}")}}" exec "$(command -v mariadb-dump || command -v mysqldump)" -uroot --all-databases --single-transaction --routines --events`
	case "MongoDB":
		ext = "archive.gz"
		dans = `P="${MONGO_INITDB_ROOT_PASSWORD:-$(cat "${MONGO_INITDB_ROOT_PASSWORD_FILE:-/dev/null}")}"; U="${MONGO_INITDB_ROOT_USERNAME:-$(cat "${MONGO_INITDB_ROOT_USERNAME_FILE:-/dev/null}")}"; exec mongodump --quiet --archive ${U:+-u "$U" -p "$P" --authenticationDatabase admin}`
	default:
		return ""
	}
	f := "/var/backups/" + nom + "." + ext
	return "#!/bin/bash\n# " + i18n.T(l, "Export de la base ; l'ancien n'est remplacé que si le nouveau est complet") +
		"\nset -euo pipefail\numask 077\ndocker exec " + nom + " sh -c '" + dans + "' | gzip > " + f + ".tmp\nmv " + f + ".tmp " + f
}

// fichierExport : ce que mirador peut surveiller ensuite.
func fichierExport(nom, moteur string) string {
	if familleExport(moteur) == "MongoDB" {
		return "/var/backups/" + nom + ".archive.gz"
	}
	return "/var/backups/" + nom + ".sql.gz"
}

// aExporter : la base suivie, comme trouverExport la veut.
func (b baseSuivie) aExporter() baseAExporter {
	x := baseAExporter{machine: b.Machine, moteur: b.Moteur}
	if n := b.Conteneur(); n != "" {
		x.noms = append(x.noms, n)
	}
	for _, t := range b.Tailles {
		x.noms = append(x.noms, t.Nom)
	}
	return x
}

// ExportAttendu : Redis est le plus souvent un cache, et une copie s'exporte
// chez son principal.
func (b baseSuivie) ExportAttendu() bool { return !b.Muette && !b.Redis() && len(b.Replication) == 0 }

func (b baseSuivie) CommandeExport() string {
	return commandeExport(b.Langue, b.Conteneur(), b.Moteur)
}
func (b baseSuivie) FichierExport() string { return fichierExport(b.Conteneur(), b.Moteur) }

// NomExport : nom du script, sans point (run-parts saute les autres).
func (b baseSuivie) NomExport() string {
	return strings.NewReplacer(".", "-", "_", "-").Replace(b.Conteneur())
}
func (b baseDocker) NomExport() string { return strings.NewReplacer(".", "-", "_", "-").Replace(b.Nom) }

func (b baseDocker) Redis() bool            { return familleExport(b.Moteur) == "Redis" }
func (b baseDocker) CommandeExport() string { return commandeExport(b.Langue, b.Nom, b.Moteur) }
func (b baseDocker) FichierExport() string  { return fichierExport(b.Nom, b.Moteur) }

// chercherExports remplit Export de chaque base, suivie ou seulement trouvée.
func (c *Console) chercherExports(q *req, bases []baseSuivie, docker []baseDocker, connues []sauvegardeConnue) {
	projets := map[string]string{} // machine et conteneur → projet Compose
	toutes := make([]baseAExporter, 0, len(bases)+len(docker))
	for _, b := range bases {
		toutes = append(toutes, b.aExporter())
	}
	for _, b := range docker {
		projets[b.Machine+"\x00"+b.Nom] = b.Projet
		if !slices.ContainsFunc(bases, func(s baseSuivie) bool { return s.Machine == b.Machine && s.Conteneur() == b.Nom }) {
			toutes = append(toutes, baseAExporter{machine: b.Machine, moteur: b.Moteur, noms: []string{b.Nom}})
		}
	}
	ech, err := c.instantParc(q.r.Context(), `node_docker_container_info{image=~"(?i).*(backup|dump|databasus|postgresus|pgbackweb).*"}`, q.t)
	if err != nil {
		ech = nil // l'essentiel est ailleurs : la page se passe de cette aide
	}
	trouver := func(b baseAExporter, conteneur string) *exportBase {
		voisines := slices.DeleteFunc(slices.Clone(toutes), func(v baseAExporter) bool {
			return v.machine != b.machine || v.moteur == b.moteur && slices.Equal(v.noms, b.noms)
		})
		if x := trouverExport(b, voisines, connues); x != nil {
			return x
		}
		projet := projets[b.machine+"\x00"+conteneur]
		for _, e := range ech {
			image := strings.ToLower(e.Etiquettes.Get("image"))
			image = image[strings.LastIndexByte(image, '/')+1:]
			if projet == "" || e.Etiquettes.Get("instance") != b.machine || e.Etiquettes.Get("project") != projet || !reImageExport.MatchString(image) {
				continue
			}
			autre := false
			for f, re := range outilsExport {
				autre = autre || f != familleExport(b.moteur) && re.MatchString(image)
			}
			if !autre {
				return &exportBase{Nom: e.Etiquettes.Get("name"), Classe: "inconnu", Texte: q.T("résultat pas suivi"), Conteneur: true}
			}
		}
		return nil
	}
	for i := range bases {
		if b := &bases[i]; !b.Muette && !b.Redis() {
			b.Export = trouver(b.aExporter(), b.Conteneur())
		}
	}
	for i := range docker {
		if b := &docker[i]; !b.Redis() {
			b.Export = trouver(baseAExporter{machine: b.Machine, moteur: b.Moteur, noms: []string{b.Nom}}, b.Nom)
		}
	}
}
