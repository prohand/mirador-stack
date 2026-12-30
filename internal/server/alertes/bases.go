// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

// Bases de données : expressions élargies à Redis, Valkey et MongoDB
// (SPEC § 431). Les anciennes sont corrigées au démarrage (correctionsExpr),
// sauf si l'utilisateur les a modifiées.
const (
	exprBaseInjoignable406 = `max by (instance, job) ({__name__=~"pg_up|mysql_up"}) == 0`
	exprBaseInjoignable    = `max by (instance, job) ({__name__=~"pg_up|mysql_up|redis_up|mongodb_up"}) == 0`

	exprBaseConnexions406 = `sum by (instance, job) (pg_stat_database_numbackends) / max by (instance, job) (pg_settings_max_connections) >= 0.85 ` +
		`or max by (instance, job) (mysql_global_status_threads_connected) / max by (instance, job) (mysql_global_variables_max_connections) >= 0.85`
	exprBaseConnexions = exprBaseConnexions406 +
		` or max by (instance, job) (redis_connected_clients) / max by (instance, job) (redis_config_maxclients) >= 0.85` +
		` or max by (instance, job) (mongodb_connections{state="current"}) / (max by (instance, job) (mongodb_connections{state="current"})` +
		` + max by (instance, job) (mongodb_connections{state="available"})) >= 0.85`

	noteBases431 = "expression élargie par Mirador (SPEC § 431) : Redis, Valkey et MongoDB"

	// ExprRetardMongo : secondes de retard de ce membre sur le plus avancé du
	// groupe (page Bases de données et règle CopieMongoEnRetard).
	ExprRetardMongo = `(max by (instance, job) (mongodb_members_optimeDate) - max by (instance, job) ` +
		`(mongodb_members_optimeDate and on (instance, job, member_idx) mongodb_members_self == 1)) / 1000`
)
