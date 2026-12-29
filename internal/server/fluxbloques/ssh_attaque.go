// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Attaque sur SSH (SPEC § 516) : une machine reçoit bien plus de mots de passe
// faux que d'habitude. ssh_echecs ne compte que par jour ; ici, un total par
// heure et par machine, sans adresse : 24 lignes par jour et par machine visée.
const (
	attaqueSSHMin   = 100 // connexions ratées en une heure
	attaqueSSHFois  = 3   // et tant de fois la plus grosse heure d'avant
	attaqueSSHRecul = 2 * secondesDuJour
	garderSSHHeures = 9 * secondesDuJour
)

// heureSSH : une heure (début, en secondes) d'une machine.
type heureSSH struct {
	heure   int64
	machine string
}

// creerHeuresSSH : la ligne sans machine dit depuis quand on compte. Sans
// elle, un parc tranquille n'aurait aucune habitude connue, et sa première
// attaque ne serait pas vue.
func creerHeuresSSH(ctx context.Context, db *sql.DB, t time.Time) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ssh_heures (
		heure INTEGER NOT NULL, machine TEXT NOT NULL, n INTEGER NOT NULL, PRIMARY KEY (heure, machine)) WITHOUT ROWID`); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO ssh_heures (heure, machine, n) SELECT ?, '', 0
		WHERE NOT EXISTS (SELECT 1 FROM ssh_heures WHERE machine = '')`, t.Unix()/3600*3600)
	return err
}

// noterHeure : à l'heure écrite par la machine, pas à celle de la réception.
// Une machine coupée une journée envoie tout d'un coup : ce n'est pas une
// attaque. Appelée avec mu tenu.
func (e *EchecsSSH) noterHeure(machine string, ms int64) {
	if machine == "" {
		return
	}
	t, maintenant := ms/1000, e.Maintenant().Unix()
	if t > maintenant || t < maintenant-garderSSHHeures {
		t = maintenant
	}
	k := heureSSH{t / 3600 * 3600, machine}
	if _, vu := e.heures[k]; !vu {
		if len(e.heures) >= maxSSHAttente {
			return
		}
		k.machine = strings.Clone(machine)
	}
	if e.heures == nil {
		e.heures = map[heureSSH]int{}
	}
	e.heures[k]++
}

func ecrireHeuresSSH(ctx context.Context, tx *sql.Tx, lot map[heureSSH]int) error {
	for k, n := range lot {
		if _, err := tx.ExecContext(ctx, `INSERT INTO ssh_heures (heure, machine, n) VALUES (?, ?, ?)
			ON CONFLICT (heure, machine) DO UPDATE SET n = n + excluded.n`, k.heure, k.machine, n); err != nil {
			return err
		}
	}
	return nil
}

// Attaques : machine → plus grosse heure des dernières 24 h, si elle dépasse
// nettement la semaine d'avant. Rien les deux premiers jours : l'habitude n'est
// pas connue.
func (e *EchecsSSH) Attaques(ctx context.Context, t time.Time) (map[string]int, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT machine, max(n) FILTER (WHERE heure > ?1 - 86400) AS jour FROM ssh_heures
		WHERE heure > ?1 - 8 * 86400 AND heure <= ?1 AND machine != ''
			AND (SELECT min(heure) FROM ssh_heures WHERE machine = '') <= ?1 - ?4
		GROUP BY machine HAVING jour >= ?2 AND jour >= ?3 * coalesce(max(n) FILTER (WHERE heure <= ?1 - 86400), 0)`,
		t.Unix(), attaqueSSHMin, attaqueSSHFois, attaqueSSHRecul)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var machine string
		var n int
		if err := rows.Scan(&machine, &n); err != nil {
			return nil, err
		}
		out[machine] = n
	}
	return out, rows.Err()
}
