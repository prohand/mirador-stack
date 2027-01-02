// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Page « Bases de données » (SPEC § 406) : PostgreSQL, MySQL / MariaDB, puis
// Redis, Valkey et MongoDB (§ 431) lus par le collecteur à travers leur exporteur (SPEC § 178). mirador ne se
// connecte jamais lui-même à une base et ne lit aucune donnée des tables.

const (
	cheminBases = "/databases"
	maxBases    = 200
	// Un relevé toutes les 10 min au plus ; montrée une journée après le
	// dernier : une base arrêtée avec sa machine doit rester visible.
	fenetreBases  = "[15m]"
	basesVuesDans = "[24h]"

	connexionsHautes = 0.85
	retardHaut       = 5 * time.Minute
	attenteHaute     = 30 * time.Minute // transaction ouverte sans rien faire
	cacheBas         = 0.90
	assezDeLectures  = "10000" // en dessous, la part lue en mémoire ne dit rien

	seriesUp = "pg_up|mysql_up|redis_up|mongodb_up"

	exprBasesTrouvees = `count(node_docker_container_database_info)`

	exprBases = `max by (instance, job, __name__) (last_over_time({__name__=~"` + seriesUp + `"}` + basesVuesDans + `))`
)

// Filtres « Garder » proposés pour le collecteur.
const (
	garderPostgres = config.GarderPostgres
	garderMySQL    = config.GarderMySQL
	garderRedis    = config.GarderRedis
	garderMongo    = config.GarderMongo
)

type replicationBase struct {
	Source  string // principal suivi ; vide : pas dit (PostgreSQL)
	Arretee bool
	Retard  float64 // s ; -1 : inconnu
}

// baseSuivie : une base, c'est un exporteur (équipement et nom).
type baseSuivie struct {
	Machine, Job, Moteur, Version string
	Etat, Texte                   string // ok, attention, erreur, gris
	Raisons                       []raisonCyber
	Muette                        bool // plus aucun relevé

	Connexions, Max float64
	Requetes        float64 // par seconde (PostgreSQL : transactions)
	Lentes          float64 // MySQL, dernière heure
	Verrous         float64 // interblocages, 24 h
	Memoire         float64 // part lue en mémoire ; -1 : trop peu de lectures
	Taille          float64 // 0 : pas connue
	Attente         float64 // plus longue transaction ouverte sans rien faire, s
	Copies          int     // PostgreSQL principal : copies branchées
	Replication     []replicationBase

	// Redis, Valkey, MongoDB (SPEC § 431).
	MemOctets, MemMax float64 // mémoire prise, et permise (0 : sans limite)
	Chassees          float64 // Redis : clés effacées faute de place, 24 h
	refuse            bool    // Redis : plein, il refuse les écritures
	ecritureRatee     bool    // Redis : dernière écriture sur le disque ratée
	absents           []string
	injoignable       bool // l'exporteur répond, pas la base

	// SPEC § 438.
	Prise       float64   // octets gagnés en 7 jours
	PriseConnue bool      // taille connue il y a 7 jours
	ReponduLe   time.Time // dernière bonne réponse, si elle ne répond plus
	SansReponse bool      // aucune bonne réponse en 7 jours
	SansCopie   bool      // machine sans sauvegarde connue
	Courbe      *courbeTW // nil : mesure pas donnée par ce moteur (SPEC § 443)
	TitreCourbe string

	Export *exportBase // SPEC § 430 ; nil : rien de trouvé
	Langue i18n.Langue
	// Remplis par completerBases (SPEC § 423).
	Support       dateFin
	Tailles       []placeBase
	TaillesDePlus int
}

func (b baseSuivie) Postgres() bool { return b.Moteur == "PostgreSQL" }

// Part lue en mémoire (en %) et taille : écrits pour la page.
func (b baseSuivie) MemoirePct() float64 { return 100 * b.Memoire }
func (b baseSuivie) Octets() int64       { return int64(b.Taille) }

func (r replicationBase) Duree() time.Duration { return time.Duration(r.Retard) * time.Second }

// Part des connexions prises, en % (0 : limite inconnue).
func (b baseSuivie) Part() float64 {
	if b.Max <= 0 {
		return 0
	}
	return min(100, 100*b.Connexions/b.Max)
}

// Titre : de quoi reconnaître la base (SPEC § 438) : son conteneur, le nom
// donné à son exporteur, ou son moteur si ce nom ne dit rien de plus.
func (b baseSuivie) Titre() string {
	if n := b.Conteneur(); n != "" {
		return n
	}
	switch strings.ToLower(b.Job) {
	case "", "postgres", "postgresql", "mysql", "mariadb", "mongodb", "mongo", "redis", "valkey":
		return b.Moteur
	}
	return b.Job
}

// Ancre de la carte dans la page.
func (b baseSuivie) Ancre() string { return ancreBase(b.Machine, b.Job) }

func (b baseSuivie) PriseOctets() int64 { return int64(b.Prise) }

func (b baseSuivie) Courbes() string {
	return "/dashboards/bases-de-donnees?instance=" + url.QueryEscape(b.Machine)
}

type vueBases struct {
	Mesures, Periodes        []lienTWChoix // des courbes (SPEC § 443)
	Bases                    []baseSuivie
	NbErreur, NbAttention    int
	NbGris, NbExportables    int // sans relevé ; bases dont on attend un export
	NbExports                int // celles qui en ont un
	Place, Prise             int64
	PriseConnue              bool
	AFaire                   []pointBase
	Incomplet                bool
	GarderPostgres, GarderMy string
	GarderRedis, GarderMongo string
	Collecteurs              []string     // pour l'aide
	ASuivre, Caches          []baseDocker // Caches : Redis et Valkey
	SauvegardesSuivies       bool
	Fichiers, Petits         []baseFichier   // SQLite, DuckDB (SPEC § 427)
	Systeme                  []groupeSysteme // caches et outils du système (SPEC § 622)
	NonCherchees             []nonCherchee   // machines où elles ne sont pas cherchées (SPEC § 434)
	Ingestion                string
}

func (c *Console) pageBases(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	v := vueBases{GarderPostgres: garderPostgres, GarderMy: garderMySQL, GarderRedis: garderRedis, GarderMongo: garderMongo}
	v.Bases = c.lireBases(ctx, q.l, q.t)
	trouvees := c.lireBasesDocker(ctx, q.l, q.t)
	v.Fichiers, v.Petits, v.Systeme = c.lireBasesFichier(ctx, q.t)
	v.NonCherchees = c.basesNonCherchees(ctx, q.t)
	v.Ingestion = lireInterface(ctx, c.db).Ingestion
	var machines []string
	for _, b := range v.Bases {
		machines = append(machines, b.Machine)
	}
	for _, b := range trouvees {
		machines = append(machines, b.Machine)
	}
	for _, l := range [][]baseFichier{v.Fichiers, v.Petits} {
		for _, b := range l {
			machines = append(machines, b.Machine)
		}
	}
	sans, connues, suivi := c.machinesSansSauvegarde(q, machines)
	v.SauvegardesSuivies = suivi
	for _, l := range [][]baseFichier{v.Fichiers, v.Petits} {
		for i := range l {
			l[i].SansSauvegarde = sans[l[i].Machine]
		}
	}
	c.completerBases(ctx, v.Bases, sans, q.t)
	if suivi {
		c.chercherExports(q, v.Bases, trouvees, connues)
	}
	for _, b := range c.basesASuivre(ctx, q.l, trouvees, v.Bases, q.t) {
		if b.Redis() {
			v.Caches = append(v.Caches, b)
			continue
		}
		b.SansSauvegarde = sans[b.Machine]
		v.ASuivre = append(v.ASuivre, b)
	}
	c.dernieresReponses(ctx, v.Bases, q.t)
	mesure, p, mesures, periodes := choixBases(q.r.URL.Query())
	v.Mesures, v.Periodes = mesures, periodes
	c.courbesBases(ctx, q, v.Bases, mesure, p)
	v.resumer(q.l)
	ms, _ := c.machines(ctx)
	for _, m := range ms {
		if m.Type == "collecteur" && m.Statut == "approuvee" {
			v.Collecteurs = append(v.Collecteurs, m.Nom)
		}
	}
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "bases", "Bases de données", "bases", v)
}

// noterBases : l'entrée du menu n'est montrée que s'il y a une base, suivie,
// trouvée sous Docker ou en fichier.
func (c *Console) noterBases(ctx context.Context, t time.Time) {
	if t.Unix()-c.basesLe.Load() < 300 {
		return
	}
	l, err := c.instantParc(ctx, exprBases, t)
	if err == nil && len(l) == 0 {
		l, err = c.instantParc(ctx, exprBasesTrouvees, t)
	}
	if err == nil && len(l) == 0 {
		l, err = c.instantParc(ctx, exprFichiersTrouve, t)
	}
	if err == nil {
		c.basesVues.Store(len(l) > 0)
		c.basesLe.Store(t.Unix())
	}
}

func cleBase(e alertes.Echantillon) string {
	return e.Etiquettes.Get("instance") + "\x00" + e.Etiquettes.Get("job")
}

func (c *Console) lireBases(ctx context.Context, l i18n.Langue, t time.Time) []baseSuivie {
	lire := func(expr string, f func(b *baseSuivie, e alertes.Echantillon), par map[string]*baseSuivie) {
		ech, err := c.instantParc(ctx, expr, t)
		if err != nil && !errors.Is(err, errSansMetriques) {
			c.lectureRatee(ctx, "bases de données", err)
		}
		for _, e := range ech {
			if b := par[cleBase(e)]; b != nil && !math.IsNaN(e.Valeur) && !math.IsInf(e.Valeur, 0) {
				f(b, e)
			}
		}
	}
	par := map[string]*baseSuivie{}
	ech, err := c.instantParc(ctx, exprBases, t)
	if err != nil && !errors.Is(err, errSansMetriques) {
		c.lectureRatee(ctx, "bases de données", err)
	}
	anciens := c.anciensNoms()
	pg, my, redis, mongo := false, false, false, false
	for _, e := range ech {
		m := e.Etiquettes.Get("instance")
		if m == "" || anciens[m] != "" || len(par) >= maxBases {
			continue
		}
		b := &baseSuivie{Langue: l, Machine: m, Job: e.Etiquettes.Get("job"), Moteur: "PostgreSQL", Muette: true, Memoire: -1}
		switch e.Etiquettes.Get("__name__") {
		case "mysql_up":
			b.Moteur, my = "MySQL", true
		case "redis_up":
			b.Moteur, redis = "Redis", true
		case "mongodb_up":
			b.Moteur, mongo = "MongoDB", true
		default:
			pg = true
		}
		par[cleBase(e)] = b
	}
	const parBase = "by (instance, job)"
	repondent := map[string]bool{}
	lire(`last_over_time({__name__=~"`+seriesUp+`"}`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) {
		b.Muette = false
		repondent[cleBase(e)] = e.Valeur == 1
	}, par)
	replication := func(b *baseSuivie, source string) *replicationBase {
		for i := range b.Replication {
			if b.Replication[i].Source == source {
				return &b.Replication[i]
			}
		}
		b.Replication = append(b.Replication, replicationBase{Source: source, Retard: -1})
		return &b.Replication[len(b.Replication)-1]
	}
	if pg {
		lire(`last_over_time(pg_static`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) {
			b.Version = versionPostgres(e.Etiquettes.Get("short_version"))
		}, par)
		lire(`sum `+parBase+` (last_over_time(pg_stat_database_numbackends`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.Connexions = e.Valeur }, par)
		lire(`max `+parBase+` (last_over_time(pg_settings_max_connections`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.Max = e.Valeur }, par)
		lire(`sum `+parBase+` (rate(pg_stat_database_xact_commit[30m]))`, func(b *baseSuivie, e alertes.Echantillon) { b.Requetes = e.Valeur }, par)
		lire(`sum `+parBase+` (increase(pg_stat_database_deadlocks[24h]))`, func(b *baseSuivie, e alertes.Echantillon) { b.Verrous = math.Round(e.Valeur) }, par)
		lire(`sum `+parBase+` (last_over_time(pg_database_size_bytes`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.Taille = e.Valeur }, par)
		lire(`max `+parBase+` (last_over_time(pg_stat_activity_max_tx_duration{state=~"idle in transaction.*"}[5m]))`, func(b *baseSuivie, e alertes.Echantillon) { b.Attente = e.Valeur }, par)
		lire(`count `+parBase+` (last_over_time(pg_stat_replication_pg_wal_lsn_diff[5m]))`, func(b *baseSuivie, e alertes.Echantillon) { b.Copies = int(e.Valeur) }, par)
		lire(`max `+parBase+` (last_over_time(pg_replication_lag_seconds`+fenetreBases+`)) and on (instance, job) last_over_time(pg_replication_is_replica`+fenetreBases+`) == 1`,
			func(b *baseSuivie, e alertes.Echantillon) { replication(b, "").Retard = max(0, e.Valeur) }, par)
		lire(`sum `+parBase+` (increase(pg_stat_database_blks_hit[1h])) / (sum `+parBase+` (increase(pg_stat_database_blks_hit[1h])) + sum `+parBase+` (increase(pg_stat_database_blks_read[1h])) > `+assezDeLectures+`)`,
			func(b *baseSuivie, e alertes.Echantillon) { b.Memoire = e.Valeur }, par)
	}
	if my {
		lire(`last_over_time(mysql_version_info`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) {
			b.Moteur, b.Version = versionMySQL(e)
		}, par)
		lire(`last_over_time(mysql_global_status_threads_connected`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) { b.Connexions = e.Valeur }, par)
		lire(`last_over_time(mysql_global_variables_max_connections`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) { b.Max = e.Valeur }, par)
		lire(`rate(mysql_global_status_queries[30m])`, func(b *baseSuivie, e alertes.Echantillon) { b.Requetes = e.Valeur }, par)
		lire(`increase(mysql_global_status_slow_queries[1h])`, func(b *baseSuivie, e alertes.Echantillon) { b.Lentes = math.Round(e.Valeur) }, par)
		lire(`increase(mysql_global_status_innodb_deadlocks[24h])`, func(b *baseSuivie, e alertes.Echantillon) { b.Verrous = math.Round(e.Valeur) }, par)
		lire(`1 - increase(mysql_global_status_innodb_buffer_pool_reads[1h]) / (increase(mysql_global_status_innodb_buffer_pool_read_requests[1h]) > `+assezDeLectures+`)`,
			func(b *baseSuivie, e alertes.Echantillon) { b.Memoire = e.Valeur }, par)
		source := func(e alertes.Echantillon) string {
			s := cmp.Or(e.Etiquettes.Get("master_host"), e.Etiquettes.Get("source_host"))
			if canal := cmp.Or(e.Etiquettes.Get("connection_name"), e.Etiquettes.Get("channel_name")); canal != "" {
				s = strings.TrimSpace(s + " (" + canal + ")")
			}
			return s
		}
		lire(`last_over_time({__name__=~"mysql_slave_status_(slave|replica)_(io|sql)_running"}`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) {
			if r := replication(b, source(e)); e.Valeur < 1 {
				r.Arretee = true
			}
		}, par)
		lire(`last_over_time({__name__=~"mysql_slave_status_seconds_behind_(master|source)"}`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) {
			replication(b, source(e)).Retard = e.Valeur
		}, par)
	}
	lirePar := func(expr string, f func(b *baseSuivie, e alertes.Echantillon)) { lire(expr, f, par) }
	if redis {
		lireRedis(lirePar)
	}
	if mongo {
		lireMongo(lirePar)
	}
	out := make([]baseSuivie, 0, len(par))
	for k, b := range par {
		slices.SortFunc(b.Replication, func(x, y replicationBase) int { return cmp.Compare(x.Source, y.Source) })
		b.juger(l, repondent[k])
		out = append(out, *b)
	}
	trierBases(out)
	return out
}

// trierBases : les plus graves d'abord.
func trierBases(l []baseSuivie) {
	rang := map[string]int{"erreur": 0, "attention": 1, "gris": 2, "ok": 3}
	slices.SortFunc(l, func(a, b baseSuivie) int {
		return cmp.Or(cmp.Compare(rang[a.Etat], rang[b.Etat]), comparerNaturel(a.Machine, b.Machine), cmp.Compare(a.Job, b.Job))
	})
}

// versionMySQL : « MySQL » ou « MariaDB », et sa version sans suffixe.
func versionMySQL(e alertes.Echantillon) (moteur, version string) {
	v := e.Etiquettes.Get("version")
	moteur = "MySQL"
	if strings.Contains(strings.ToLower(v+e.Etiquettes.Get("version_comment")), "mariadb") {
		moteur = "MariaDB"
	}
	version, _, _ = strings.Cut(v, "-")
	return moteur, version
}

// signaler : une raison de plus ; l'état ne fait que s'aggraver.
func (b *baseSuivie) signaler(etat, texte, detail string) {
	if etat == "erreur" || b.Etat != "erreur" {
		b.Etat = etat
	}
	b.Raisons = append(b.Raisons, raisonCyber{texte, detail})
	b.Texte = textesEtatBase[b.Etat]
}

var textesEtatBase = map[string]string{"ok": "en marche", "attention": "à surveiller", "erreur": "problème"}

// juger : état d'une base, et pourquoi (mêmes seuils que les alertes).
func (b *baseSuivie) juger(l i18n.Langue, repond bool) {
	b.Etat, b.Texte = "ok", textesEtatBase["ok"]
	switch {
	case b.Muette:
		b.Etat, b.Texte = "gris", "plus de relevé"
		b.Raisons = []raisonCyber{{Texte: "l'exporteur, le collecteur ou l'agent ne répond plus"}}
		return
	case !repond:
		b.injoignable = true
		b.Etat, b.Texte = "erreur", "injoignable"
		b.Raisons = []raisonCyber{{Texte: "l'exporteur répond, pas la base : arrêtée, pleine, ou mot de passe refusé"}}
		return
	}
	if b.Max > 0 && b.Connexions/b.Max >= connexionsHautes {
		b.signaler("attention", "connexions presque toutes prises", "")
	}
	for _, r := range b.Replication {
		switch {
		case r.Arretee:
			b.signaler("erreur", "copie arrêtée", r.Source)
		case r.Retard >= retardHaut.Seconds():
			b.signaler("attention", "copie en retard", i18n.Valeur(l, dureeLisible(time.Duration(r.Retard)*time.Second)))
		}
	}
	b.jugerRedisMongo()
	if b.Attente >= attenteHaute.Seconds() {
		b.signaler("attention", "transaction oubliée depuis", i18n.Valeur(l, dureeLisible(time.Duration(b.Attente)*time.Second)))
	}
}

// MemoireBasse : la base relit souvent le disque (pas une alerte : normal
// après un redémarrage ou pour des rapports).
func (b baseSuivie) MemoireBasse() bool { return b.SQL() && b.Memoire >= 0 && b.Memoire < cacheBas }

// versionPostgres : « 16.16.0 » (forme de l'exporteur) → « 16.16 ».
func versionPostgres(v string) string {
	if p := strings.Split(v, "."); len(p) == 3 && p[0] >= "10" && len(p[0]) == 2 {
		return p[0] + "." + p[1]
	}
	return v
}
