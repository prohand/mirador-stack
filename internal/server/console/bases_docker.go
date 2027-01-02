// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/finsupport"
	"mirador-stack/internal/server/taches"
)

// Bases sous Docker, versions, tailles et sauvegardes de la page « Bases de
// données » (SPEC § 423). L'agent signale les conteneurs de bases et lit leur
// exporteur ; cette page donne le bloc à coller pour en suivre une de plus.

const exprBasesDocker = `max by (instance, name, project, engine, image, network, exporter) (timestamp(node_docker_container_database_info))`

var moteursDocker = map[string]string{"postgres": "PostgreSQL", "mysql": "MySQL", "mariadb": "MariaDB",
	"redis": "Redis", "valkey": "Valkey", "mongodb": "MongoDB"}

// baseDocker : un conteneur de base trouvé par un agent.
type baseDocker struct {
	Machine, Nom, Projet, Moteur, Version, Image, Reseau, Exporteur string

	Support        dateFin
	SansSauvegarde bool
	Export         *exportBase
	Script         string // à coller sur la machine ; vide : voir Empechement
	Empechement    string
	Erreur         string // exporteur trouvé, mais illisible
	Langue         i18n.Langue
}

func (b baseDocker) Lien() string { return lienConteneur(b.Machine, b.Nom) }

func (b baseDocker) LienExporteur() string { return lienConteneur(b.Machine, b.Exporteur) }

func lienConteneur(machine, nom string) string {
	return "/containers/" + url.PathEscape(machine) + "/" + url.PathEscape(nom)
}

// Conteneur : nom du conteneur si la base est lue par l'agent sous Docker.
func (b baseSuivie) Conteneur() string {
	nom, ok := strings.CutPrefix(b.Job, config.PrefixeJobDocker)
	if !ok {
		return ""
	}
	return nom
}

func (b baseSuivie) LienConteneur() string { return lienConteneur(b.Machine, b.Conteneur()) }

func (b baseSuivie) LienLogs() string {
	return "/logs?" + url.Values{"host": {b.Machine}, "container": {b.Conteneur()}}.Encode()
}

// placeBase : une base du serveur PostgreSQL et ce qu'elle a pris en 7 jours.
type placeBase struct {
	Nom    string
	Octets int64
	Prise  int64 // octets gagnés en 7 jours
	Connue bool  // mesurée il y a 7 jours
}

// MontrerTailles : la liste dit plus que la case « Taille » de la carte.
func (b baseSuivie) MontrerTailles() bool {
	return len(b.Tailles) > 1 || len(b.Tailles) == 1 && b.Tailles[0].Connue
}

var (
	rePgImage      = regexp.MustCompile(`(?:^|[-_.])pg(\d{2})(?:$|[-_.])`)
	reVersionImage = regexp.MustCompile(`^v?(\d+(?:\.\d+)*)(?:$|[-_])`)
	// Noms écrits dans le bloc à coller : rien que ce que Docker accepte. Ils
	// viennent d'un agent : une machine piratée ne doit pas pouvoir y glisser
	// une commande.
	reNomDocker = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
)

// versionImage : version de la base d'après son image ("" : pas dite, comme
// « latest »).
func versionImage(image string) string {
	image, _, _ = strings.Cut(image, "@")
	image = image[strings.LastIndexByte(image, '/')+1:]
	nom, v, _ := strings.Cut(image, ":")
	if m := rePgImage.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	if nom == "sha256" || strings.HasPrefix(nom, "timescaledb") || strings.HasPrefix(nom, "pgvec") || strings.HasPrefix(nom, "vchord") {
		return "" // empreinte, ou version de l'extension, pas de la base
	}
	if m := reVersionImage.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	return ""
}

// lireBasesDocker : bases trouvées par les agents, suivies ou non.
func (c *Console) lireBasesDocker(ctx context.Context, l i18n.Langue, t time.Time) []baseDocker {
	ech, err := c.instantParc(ctx, exprBasesDocker, t)
	if err != nil {
		if !errors.Is(err, errSansMetriques) {
			c.lectureRatee(ctx, "bases sous Docker", err)
		}
		return nil
	}
	// Le plus récent d'abord : une base tout juste suivie a deux séries
	// pendant quelques minutes.
	slices.SortStableFunc(ech, func(a, b alertes.Echantillon) int { return cmp.Compare(b.Valeur, a.Valeur) })
	anciens := c.anciensNoms()
	vus := map[string]bool{}
	var out []baseDocker
	for _, e := range ech {
		g := e.Etiquettes.Get
		b := baseDocker{Machine: g("instance"), Nom: g("name"), Projet: g("project"), Moteur: moteursDocker[g("engine")], Image: g("image"),
			Reseau: g("network"), Exporteur: g("exporter"), Langue: l}
		k := b.Machine + "\x00" + b.Nom
		if b.Machine == "" || b.Nom == "" || b.Moteur == "" || anciens[b.Machine] != "" || vus[k] || len(out) >= maxBases {
			continue
		}
		vus[k] = true
		b.Version = versionImage(b.Image)
		b.Support = nouvelleDateFin(finsupport.Base(b.Moteur, b.Version), t)
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b baseDocker) int {
		return cmp.Or(comparerNaturel(a.Machine, b.Machine), comparerNaturel(a.Nom, b.Nom))
	})
	return out
}

// basesASuivre : celles qui n'ont pas de carte, avec le bloc à coller.
func (c *Console) basesASuivre(ctx context.Context, l i18n.Langue, trouvees []baseDocker, suivies []baseSuivie, t time.Time) []baseDocker {
	deja := map[string]bool{}
	for _, b := range suivies {
		// Exporteur d'un collecteur au même nom que le conteneur : déjà suivie.
		if !b.Muette {
			deja[b.Machine+"\x00"+strings.TrimPrefix(b.Job, config.PrefixeJobDocker)] = true
		}
	}
	var out []baseDocker
	var motifs, podman map[string]float64
	for _, b := range trouvees {
		if deja[b.Machine+"\x00"+b.Nom] {
			continue
		}
		if motifs == nil {
			motifs = c.parEtiquette(ctx, `max by (instance, job, motif) (last_over_time(mirador_releve_erreur{job=~"docker/.+"}[5m]))`, t, "instance", "job", "motif")
			podman = c.parEtiquette(ctx, `max by (instance) (last_over_time(mirador_conteneurs_moteur_info{moteur="podman"}[15m]))`, t, "instance")
		}
		if b.Exporteur != "" {
			lui, cle := map[string]float64{}, b.Machine+"\x00"+config.PrefixeJobDocker+b.Nom+"\x00"
			for k, v := range motifs {
				if m, ok := strings.CutPrefix(k, cle); ok {
					lui[m] = v
				}
			}
			if b.Erreur = "exporteur trouvé, première lecture dans une minute"; len(lui) > 0 {
				b.Erreur = texteMotifExporteur(lui)
			}
		}
		b.Script, b.Empechement = scriptBase(l, b)
		if _, ok := podman[b.Machine]; ok {
			b.Script, b.Empechement = "", "Podman : lancer l'exporteur à la main, avec l'étiquette mirador.base (voir l'aide)."
		}
		out = append(out, b)
	}
	return out
}

// scriptBase : un seul bloc à coller sur la machine. Il fabrique lui-même le
// mot de passe, crée le compte de lecture dans la base et lance l'exporteur ;
// mirador ne voit jamais ce mot de passe. Il peut être relancé sans risque.
func scriptBase(l i18n.Langue, b baseDocker) (script, empechement string) {
	if !reNomDocker.MatchString(b.Nom) || b.Reseau == "" {
		return "", "Réseau ou nom du conteneur illisible."
	}
	if b.Reseau == "host" || b.Reseau == "none" || strings.HasPrefix(b.Reseau, "container:") {
		return "", "Ce conteneur n'a pas son propre réseau Docker : lancer l'exporteur à la main, avec l'étiquette mirador.base (voir l'aide)."
	}
	if !reNomDocker.MatchString(b.Reseau) {
		return "", "Réseau ou nom du conteneur illisible."
	}
	var s strings.Builder
	ligne := func(x string) { s.WriteString(x + "\n") }
	reseau := b.Reseau
	ligne("(set -eu")
	ligne("BASE=" + b.Nom)
	if b.Moteur != "Redis" && b.Moteur != "Valkey" {
		ligne(`MDP=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')`)
	}
	if reseau == "bridge" {
		// Sur le réseau par défaut, Docker ne résout pas les noms.
		reseau = "mirador-bases"
		ligne("# " + i18n.T(l, "Réseau commun à la base et à son exporteur"))
		ligne("docker network inspect mirador-bases >/dev/null 2>&1 || docker network create mirador-bases")
		ligne("docker network connect mirador-bases $BASE 2>/dev/null || true")
	}
	if b.Moteur != "Redis" && b.Moteur != "Valkey" {
		ligne("# " + i18n.T(l, "Compte qui ne voit que l'état de la base, pas vos données"))
	}
	image, options, reglages := "", "", ""
	switch b.Moteur {
	case "Redis", "Valkey":
		image, options, reglages = scriptRedis(l, ligne)
	case "MongoDB":
		image, options, reglages = scriptMongo(ligne)
	case "PostgreSQL":
		ligne(`docker exec -i $BASE sh -c 'psql -q -v ON_ERROR_STOP=1 -U "${POSTGRES_USER:-postgres}" -d postgres' <<SQL`)
		ligne(`SET client_min_messages = warning;`)
		ligne(`SELECT 'CREATE USER mirador' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mirador') \gexec`)
		ligne(`ALTER USER mirador CONNECTION LIMIT 5 PASSWORD '$MDP';`)
		ligne(`GRANT pg_monitor TO mirador;`)
		image = "quay.io/prometheuscommunity/postgres-exporter"
		reglages = `-e DATA_SOURCE_URI="$BASE:5432/postgres?sslmode=disable" -e DATA_SOURCE_USER=mirador -e DATA_SOURCE_PASS`
		ligne("SQL")
		ligne(`export DATA_SOURCE_PASS="$MDP"`) // jamais sur la ligne de commande : « ps » la montre
	default:
		ligne(`docker exec -i $BASE sh -c 'MYSQL_PWD="${MARIADB_ROOT_PASSWORD:-${MYSQL_ROOT_PASSWORD:-$(cat "${MARIADB_ROOT_PASSWORD_FILE:-${MYSQL_ROOT_PASSWORD_FILE:-/dev/null}}")}}" exec "$(command -v mariadb || command -v mysql)" -uroot' <<SQL`)
		ligne(`CREATE USER IF NOT EXISTS 'mirador'@'%' IDENTIFIED BY '$MDP';`)
		ligne(`ALTER USER 'mirador'@'%' IDENTIFIED BY '$MDP' WITH MAX_USER_CONNECTIONS 3;`)
		ligne(`GRANT PROCESS, REPLICATION CLIENT ON *.* TO 'mirador'@'%';`)
		ligne(`/*M!100502 GRANT SLAVE MONITOR ON *.* TO 'mirador'@'%' */;`)
		image, options = "prom/mysqld-exporter", " --mysqld.address=$BASE:3306 --mysqld.username=mirador"
		reglages = `-e MYSQLD_EXPORTER_PASSWORD`
		ligne("SQL")
		ligne(`export MYSQLD_EXPORTER_PASSWORD="$MDP"`)
	}
	ligne("# " + i18n.T(l, "Exporteur : aucun port ouvert, l'agent le lit par le réseau de Docker"))
	ligne("docker rm -f mirador-$BASE >/dev/null 2>&1 || true")
	ligne(`docker run -d --name mirador-$BASE --label mirador.base=$BASE --network ` + reseau + ` \`)
	ligne(`  --restart unless-stopped --read-only --cap-drop ALL --security-opt no-new-privileges \`)
	ligne("  " + reglages + ` \`)
	ligne("  " + image + options)
	s.WriteString(")")
	return s.String(), ""
}

// completerBases : ce que la page montre en plus des cartes de lireBases :
// fin de support, sauvegarde de la machine, taille de chaque base.
func (c *Console) completerBases(ctx context.Context, bases []baseSuivie, sans map[string]bool, t time.Time) {
	par := map[string]*baseSuivie{}
	for i := range bases {
		b := &bases[i]
		par[b.Machine+"\x00"+b.Job] = b
		if b.Muette {
			continue
		}
		b.Support = nouvelleDateFin(finsupport.Base(b.Moteur, b.Version), t)
		// À faire un jour, mais la base va bien : listé en haut de la page,
		// sans changer son état (SPEC § 438).
		b.SansCopie = sans[b.Machine] && !b.Redis() // Redis : souvent un simple cache
	}
	const (
		serie = `pg_database_size_bytes{datname!~"template[01]"}`
		par3  = `max by (instance, job, datname) `
	)
	tailles, err := c.instantParc(ctx, par3+`(last_over_time(`+serie+fenetreBases+`))`, t)
	if err != nil {
		if !errors.Is(err, errSansMetriques) {
			c.lectureRatee(ctx, "taille des bases", err)
		}
		return
	}
	avant := c.parEtiquette(ctx, par3+`(last_over_time(`+serie+fenetreBases+` offset 7d))`, t, "instance", "job", "datname")
	for _, e := range tailles {
		b := par[cleBase(e)]
		if b == nil {
			continue
		}
		x := placeBase{Nom: e.Etiquettes.Get("datname"), Octets: int64(e.Valeur)}
		if v, ok := avant[cleBase(e)+"\x00"+x.Nom]; ok {
			x.Prise, x.Connue = int64(e.Valeur-v), true
			b.Prise, b.PriseConnue = b.Prise+e.Valeur-v, true
		}
		b.Tailles = append(b.Tailles, x)
	}
	for i := range bases {
		ts := bases[i].Tailles
		slices.SortFunc(ts, func(a, b placeBase) int { return cmp.Or(cmp.Compare(b.Octets, a.Octets), cmp.Compare(a.Nom, b.Nom)) })
		if len(ts) > maxTailles {
			bases[i].Tailles, bases[i].TaillesDePlus = ts[:maxTailles], len(ts)-maxTailles
		}
	}
	trierBases(bases)
}

// maxTailles : bases montrées par carte, les plus grosses d'abord.
const maxTailles = 5

// machinesSansSauvegarde : parmi ces machines, celles qu'aucune sauvegarde
// connue ne couvre. Mêmes règles que la page Sauvegardes : suivi éteint,
// machine exclue ou sauvegardée à la main : rien n'est dit. Rend aussi les
// sauvegardes connues ; suivi faux : pas de réponse possible.
func (c *Console) machinesSansSauvegarde(q *req, machines []string) (sans map[string]bool, connues []sauvegardeConnue, suivi bool) {
	ctx := q.r.Context()
	cv := c.lireCouverture(ctx)
	if !cv.Actif || len(machines) == 0 {
		return nil, nil, false
	}
	dt := c.donneesTaches(q, "")
	if dt.relevesIllisibles {
		return nil, nil, false // dans le doute, pas de fausse alarme
	}
	mots := taches.LireMots(ctx, c.db)
	lignes := c.toutesSauvegardes(q, dt, mots)
	ok := couvertes(lignes, dt.det, mots)
	out := map[string]bool{}
	for _, m := range machines {
		_, manuelle := cv.Manuelles[m]
		_, exclue := cv.Exclus[m]
		if !manuelle && !exclue && !estCouverte(ok, m) {
			out[m] = true
		}
	}
	return out, sauvegardesConnues(q, lignes, dt.det), true
}

// toutesSauvegardes : sauvegardes suivies et fichiers, avant tout filtre.
func (c *Console) toutesSauvegardes(q *req, dt donneesTaches, mots []string) []ligneSauv {
	ctx := q.r.Context()
	parc, _ := c.parcChoix(ctx)
	var out []ligneSauv
	for _, l := range dt.Suivies {
		if taches.EstSauvegarde(l.T, mots) {
			out = append(out, ligneDeTache(q, l, parc.site[l.T.Machine], mots))
		}
	}
	return append(out, c.fichiersSauv(ctx, q, parc.site)...)
}

// finBase : une base et la fin des correctifs de sa version.
type finBase struct {
	Machine, Nom, Version string
	Fin                   dateFin
}

// basesFinies : bases dont la version ne reçoit plus de correctifs, ou dans
// moins de 30 jours, pour la vue d'ensemble.
func (c *Console) basesFinies(ctx context.Context, t time.Time) []string {
	var out []string
	for _, x := range c.finsBases(ctx, t) {
		if x.Fin.Passee() || x.Fin.dans(joursEcheanceUrgent) {
			out = append(out, x.Nom+" ("+x.Machine+", "+x.Version+")")
		}
	}
	slices.SortFunc(out, comparerNaturel)
	return out
}

// finsBases : une seule requête, et seulement si une base est connue. Sans
// date connue pour sa version, une base n'y est pas.
func (c *Console) finsBases(ctx context.Context, t time.Time) []finBase {
	if !c.basesVues.Load() {
		return nil
	}
	ech, err := c.instantParc(ctx, `last_over_time({__name__=~"pg_static|mysql_version_info|redis_instance_info|mongodb_version_info|node_docker_container_database_info"}`+fenetreBases+`)`, t)
	if err != nil {
		return nil
	}
	anciens := c.anciensNoms()
	versions := map[string][2]string{} // base → moteur, version
	for _, e := range ech {
		g := e.Etiquettes.Get
		if g("instance") == "" || anciens[g("instance")] != "" {
			continue
		}
		cle, moteur, version := cleBase(e), "PostgreSQL", versionPostgres(g("short_version"))
		switch g("__name__") {
		case "mysql_version_info":
			moteur, version = versionMySQL(e)
		case "redis_instance_info":
			if moteur, version = "Redis", g("redis_version"); g("valkey_version") != "" {
				moteur, version = "Valkey", g("valkey_version")
			}
		case "mongodb_version_info":
			moteur, version = "MongoDB", g("mongodb")
		case "node_docker_container_database_info":
			cle, moteur, version = g("instance")+"\x00"+config.PrefixeJobDocker+g("name"), moteursDocker[g("engine")], versionImage(g("image"))
			if versions[cle][1] != "" {
				continue // la base elle-même dit mieux sa version que son image
			}
		}
		versions[cle] = [2]string{moteur, version}
	}
	var out []finBase
	for k, v := range versions {
		if d := nouvelleDateFin(finsupport.Base(v[0], v[1]), t); d.Connue() {
			machine, nom, _ := strings.Cut(k, "\x00")
			out = append(out, finBase{machine, strings.TrimPrefix(nom, config.PrefixeJobDocker), v[0] + " " + v[1], d})
		}
	}
	return out
}

// baseDuConteneur : cette base est-elle connue ? (lien depuis sa fiche)
func (c *Console) baseDuConteneur(ctx context.Context, machine, nom string, t time.Time) bool {
	ech, err := c.instant(ctx, `count(node_docker_container_database_info{instance=`+strconv.Quote(machine)+`, name=`+strconv.Quote(nom)+`})`, t)
	return err == nil && len(ech) > 0
}
