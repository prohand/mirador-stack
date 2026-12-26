// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Redis, Valkey et MongoDB sur la page « Bases de données » (SPEC § 431), lus
// par redis_exporter et mongodb_exporter comme les autres.

const memoireRedisHaute = 0.9 // part de maxmemory

// lecteurBases : fonction de lecture de lireBases (une requête, une valeur
// rangée dans la bonne base).
type lecteurBases func(expr string, f func(b *baseSuivie, e alertes.Echantillon))

func lireRedis(lire lecteurBases) {
	const par = "max by (instance, job) "
	lire(`last_over_time(redis_instance_info`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) {
		g := e.Etiquettes.Get
		if b.Moteur, b.Version = "Redis", g("redis_version"); g("valkey_version") != "" {
			b.Moteur, b.Version = "Valkey", g("valkey_version")
		}
		b.refuse = g("maxmemory_policy") == "noeviction"
	})
	lire(par+`(last_over_time(redis_connected_clients`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.Connexions = e.Valeur })
	lire(par+`(last_over_time(redis_config_maxclients`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.Max = e.Valeur })
	lire(par+`(rate(redis_commands_processed_total[30m]))`, func(b *baseSuivie, e alertes.Echantillon) { b.Requetes = e.Valeur })
	lire(par+`(last_over_time(redis_memory_used_bytes`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.MemOctets = e.Valeur })
	lire(par+`(last_over_time(redis_memory_max_bytes`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.MemMax = e.Valeur })
	lire(par+`(increase(redis_evicted_keys_total[24h]))`, func(b *baseSuivie, e alertes.Echantillon) { b.Chassees = math.Round(e.Valeur) })
	lire(par+`(last_over_time(redis_connected_slaves`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.Copies = int(e.Valeur) })
	lire(`max by (instance, job, master_host) (last_over_time(redis_master_link_up`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) {
		b.Replication = append(b.Replication, replicationBase{Source: e.Etiquettes.Get("master_host"), Arretee: e.Valeur < 1, Retard: 0})
	})
	lire(`min by (instance, job) (last_over_time({__name__=~"redis_rdb_last_bgsave_status|redis_aof_last_write_status"}`+fenetreBases+`))`,
		func(b *baseSuivie, e alertes.Echantillon) { b.ecritureRatee = e.Valeur < 1 })
	lire(par+`(increase(redis_keyspace_hits_total[1h])) / (`+par+`(increase(redis_keyspace_hits_total[1h])) + `+par+`(increase(redis_keyspace_misses_total[1h])) > `+assezDeLectures+`)`,
		func(b *baseSuivie, e alertes.Echantillon) { b.Memoire = e.Valeur })
}

func lireMongo(lire lecteurBases) {
	const par = "max by (instance, job) "
	lire(`last_over_time(mongodb_version_info`+fenetreBases+`)`, func(b *baseSuivie, e alertes.Echantillon) { b.Version = e.Etiquettes.Get("mongodb") })
	lire(par+`(last_over_time(mongodb_connections{state="current"}`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.Connexions = e.Valeur })
	lire(par+`(last_over_time(mongodb_connections{state="current"}`+fenetreBases+`)) + `+par+`(last_over_time(mongodb_connections{state="available"}`+fenetreBases+`))`,
		func(b *baseSuivie, e alertes.Echantillon) { b.Max = e.Valeur })
	lire(`sum by (instance, job) (rate(mongodb_op_counters_total[30m]))`, func(b *baseSuivie, e alertes.Echantillon) { b.Requetes = e.Valeur })
	lire(par+`(last_over_time(mongodb_ss_wt_cache_bytes_currently_in_the_cache`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.MemOctets = e.Valeur })
	lire(par+`(last_over_time(mongodb_ss_wt_cache_maximum_bytes_configured`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.MemMax = e.Valeur })
	lire(`sum by (instance, job) (last_over_time(mongodb_dbstats_totalSize`+fenetreBases+`))`, func(b *baseSuivie, e alertes.Echantillon) { b.Taille = e.Valeur })
	// Groupe de copies : ce membre est-il en retard sur le plus avancé ?
	lire(`last_over_time(mongodb_members_state[5m]) and on (instance, job, member_idx) last_over_time(mongodb_members_self[5m]) == 1`, func(b *baseSuivie, e alertes.Echantillon) {
		switch e.Valeur {
		case 1: // PRIMARY : c'est lui la référence
		case 2, 7: // SECONDARY, ARBITER
			if e.Valeur == 2 {
				b.Replication = []replicationBase{{Retard: 0}}
			}
		default: // reprise, retour en arrière, synchronisation…
			b.Replication = []replicationBase{{Arretee: true}}
		}
	})
	lire(alertes.ExprRetardMongo, func(b *baseSuivie, e alertes.Echantillon) {
		if len(b.Replication) == 1 {
			b.Replication[0].Retard = max(0, e.Valeur)
		}
	})
	lire(`count by (instance, job) (last_over_time(mongodb_members_state[5m]) == 2) and on (instance, job) (last_over_time(mongodb_members_state[5m]) == 1 and on (instance, job, member_idx) last_over_time(mongodb_members_self[5m]) == 1)`,
		func(b *baseSuivie, e alertes.Echantillon) { b.Copies = int(e.Valeur) })
	lire(`last_over_time(mongodb_members_health[5m]) == 0`, func(b *baseSuivie, e alertes.Echantillon) {
		b.absents = append(b.absents, e.Etiquettes.Get("member_idx"))
	})
}

// jugerRedisMongo : raisons propres à ces moteurs (mêmes seuils que les alertes).
func (b *baseSuivie) jugerRedisMongo() {
	if b.ecritureRatee {
		b.signaler("erreur", "dernière écriture sur le disque ratée : Redis refuse alors les écritures", "")
	}
	// Sans « noeviction », Redis plein efface les plus vieilles clés : le
	// fonctionnement normal d'un cache.
	if b.Redis() && b.refuse && b.PartMemoire() >= 100*memoireRedisHaute {
		b.signaler("erreur", "mémoire presque pleine : les écritures seront refusées", "")
	}
	for _, m := range b.absents {
		b.signaler("attention", "membre injoignable", m)
	}
}

// Redis : Redis ou Valkey.
func (b baseSuivie) Redis() bool { return b.Moteur == "Redis" || b.Moteur == "Valkey" }

func (b baseSuivie) Mongo() bool { return b.Moteur == "MongoDB" }

// SQL : PostgreSQL, MySQL ou MariaDB.
func (b baseSuivie) SQL() bool { return !b.Redis() && !b.Mongo() }

// PartMemoire : part de la mémoire permise, en % (0 : sans limite).
func (b baseSuivie) PartMemoire() float64 {
	if b.MemMax <= 0 {
		return 0
	}
	return min(100, 100*b.MemOctets/b.MemMax)
}

func (b baseSuivie) MemoireOctets() int64 { return int64(b.MemOctets) }
func (b baseSuivie) MemoireMax() int64    { return int64(b.MemMax) }

// scriptRedis : Redis n'a pas de compte de lecture qui survive à un
// redémarrage sans toucher à sa configuration : l'exporteur reçoit donc le mot
// de passe de la base, lu sur la machine, et n'en sort pas.
func scriptRedis(l i18n.Langue, ligne func(string)) (image, options, reglages string) {
	ligne("# " + i18n.T(l, "Mot de passe de Redis, s'il en a un : lu dans le conteneur, sinon à écrire entre les guillemets"))
	ligne(`MDP=''`)
	ligne(`[ -n "$MDP" ] || MDP=$(docker exec $BASE sh -c 'cat "${REDIS_PASSWORD_FILE:-/dev/null}"; printf %s "${REDIS_PASSWORD:-${VALKEY_PASSWORD:-}}"')`)
	ligne(`[ -n "$MDP" ] || MDP=$(docker inspect -f '{{range .Args}}{{println .}}{{end}}' $BASE | sed -n '/^--requirepass$/{n;p;q}')`)
	ligne(`REDISCLI_AUTH="$MDP" VALKEYCLI_AUTH="$MDP" docker exec -e REDISCLI_AUTH -e VALKEYCLI_AUTH $BASE sh -c '"$(command -v redis-cli || command -v valkey-cli)" ping' 2>/dev/null | grep -q PONG || { echo "` +
		i18n.T(l, "Mot de passe refusé : l'écrire dans MDP") + `"; exit 1; }`)
	ligne(`export REDIS_PASSWORD="$MDP"`)
	return "oliver006/redis_exporter", "", `-e REDIS_ADDR=redis://$BASE:6379 -e REDIS_PASSWORD`
}

func scriptMongo(ligne func(string)) (image, options, reglages string) {
	ligne(`docker exec -i $BASE sh -c 'P="${MONGO_INITDB_ROOT_PASSWORD:-$(cat "${MONGO_INITDB_ROOT_PASSWORD_FILE:-/dev/null}")}"; U="${MONGO_INITDB_ROOT_USERNAME:-$(cat "${MONGO_INITDB_ROOT_USERNAME_FILE:-/dev/null}")}"; exec "$(command -v mongosh || command -v mongo)" --quiet ${U:+-u "$U" -p "$P" --authenticationDatabase admin} admin /dev/stdin' <<JS`)
	ligne(`const c = {pwd: '$MDP', roles: [{role: 'clusterMonitor', db: 'admin'}]};`)
	ligne(`if (db.getUser('mirador')) { db.updateUser('mirador', c) } else { db.createUser({user: 'mirador', ...c}) }`)
	ligne("JS")
	ligne(`export MONGODB_URI="mongodb://mirador:$MDP@$BASE:27017/admin?directConnection=true"`)
	return "percona/mongodb_exporter:0.44", " --compatible-mode --collector.diagnosticdata --collector.dbstats --collector.replicasetstatus",
		`-e MONGODB_URI`
}
