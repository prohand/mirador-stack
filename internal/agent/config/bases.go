// SPDX-License-Identifier: GPL-3.0-or-later

package config

// Filtres « Garder » des bases de données (SPEC § 406 et 423), 200 caractères
// au plus : ce que lisent la page, ses courbes et ses alertes, rien d'autre.
// Proposés à coller pour le collecteur, appliqués d'office par l'agent.
const (
	GarderPostgres = `pg_(up|static|replication_(is|lag).*|settings_max_connections|stat_activity_max_tx.*|stat_database_(blks|deadl|numb|xact|temp_b).*|database_size_bytes|stat_replication_pg_wal_lsn_diff)`
	GarderMySQL    = `mysql_(up|version_info|slave_status_.*(running|errno|behind_.*)|global_.*_(max_connections|threads_(conn|run).*|.*queries|innodb_deadlocks|innodb_buffer_pool_(size|read.*)|read_only))`
	// Redis et Valkey, MongoDB (SPEC § 431).
	GarderRedis = `redis_(up|instance_info|connected_(clients|slaves)|config_maxclients|memory_(used|max)_bytes|(commands_processed|keyspace_(hits|misses)|evicted_keys|rejected_connections)_total|master_link_up|rdb_(last_bgsave_status|last_save_timestamp_seconds|changes_since_last_save)|aof_(enabled|last_write_status))`
	GarderMongo = `mongodb_(up|version_info|connections|op_counters_total|dbstats_totalSize|members_(self|health|state|optimeDate)|ss_wt_cache_(bytes_currently_in_the_cache|maximum_bytes_configured))`
)

// PrefixeJobDocker : étiquette « job » d'une base lue par l'agent sous Docker
// (SPEC § 423) : « docker/ » puis le nom du conteneur. Le « / » est refusé
// dans le nom d'un exporteur de collecteur : les deux ne se mélangent jamais.
const PrefixeJobDocker = "docker/"
