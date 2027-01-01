// SPDX-License-Identifier: GPL-3.0-or-later

package traficweb

import (
	"context"
	"database/sql"
	"time"

	"mirador-stack/internal/protocole"
)

// Erreurs 5xx gardées 24 h (SPEC § 219.17) : réglage « Garder les erreurs
// 5xx 24 h », coupé par défaut. Rangées dans SQLite (migration 0060), 5 000
// au plus par machine sur 24 h (environ 1,5 Mo) ; au-delà, comptées par
// heure seulement.
const (
	GardeErreurs      = 24 * time.Hour
	MaxErreursMachine = 5000
	// lectureMaxErreurs : lignes lues au plus pour une page (le filtre est
	// appliqué en Go, comme pour le direct).
	lectureMaxErreurs = 50_000
)

// EnregistrerErreurs : range les 5xx reçues d'une machine (déjà validées,
// heures ramenées à celle du serveur, en ms). Les lignes au-delà de la
// borne par machine et les « perdues » de l'agent sont comptées par heure.
func EnregistrerErreurs(ctx context.Context, db *sql.DB, machine int64, lignes []protocole.DirectLigne, perdues int, t time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	// Plus vieilles que 24 h : effacées ici (la purge générale ne passe
	// qu'une fois par jour).
	if _, err := tx.ExecContext(ctx, `DELETE FROM trafic_web_erreur WHERE machine_id = ? AND t < ?`,
		machine, t.Add(-GardeErreurs).UnixMilli()); err != nil {
		return err
	}
	var deja int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM trafic_web_erreur WHERE machine_id = ? AND t >= ?`,
		machine, t.Add(-GardeErreurs).UnixMilli()).Scan(&deja); err != nil {
		return err
	}
	place := max(0, MaxErreursMachine-deja)
	if len(lignes) > place {
		perdues += len(lignes) - place
		lignes = lignes[:place]
	}
	if len(lignes) > 0 {
		st, err := tx.PrepareContext(ctx, `INSERT INTO trafic_web_erreur(machine_id, t, site, methode, chemin, code, duree, octets, client, logiciel, origine, duree_app)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, l := range lignes {
			if _, err := st.ExecContext(ctx, machine, l.T, l.Site, l.Methode, l.Chemin, l.Code, l.Duree, l.Octets, l.Client, l.Logiciel, l.Origine, l.DureeApp); err != nil {
				return err
			}
		}
	}
	if perdues > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO trafic_web_erreur_perdues(machine_id, heure, n) VALUES (?, ?, ?)
			ON CONFLICT(machine_id, heure) DO UPDATE SET n = n + excluded.n`, machine, t.Unix()/3600*3600, perdues); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LigneErreur : une 5xx gardée, avec le nom de sa machine.
type LigneErreur struct {
	Machine string
	protocole.DirectLigne
}

// ListerErreurs : les 5xx des dernières 24 h, la plus récente d'abord, des
// machines permises (nil : toutes ; périmètre du compte) qui passent garde
// (nil : toutes), limite au plus ; machine 0 : toutes. perdues : 5xx non
// gardées sur la période (machines permises).
func ListerErreurs(ctx context.Context, db *sql.DB, machine int64, site string, t time.Time, limite int,
	permise func(string) bool, garde func(*LigneErreur) bool) (out []LigneErreur, perdues int, err error) {
	depuis := t.Add(-GardeErreurs)
	q := `SELECT m.nom, e.t, e.site, e.methode, e.chemin, e.code, e.duree, e.octets, e.client, e.logiciel, e.origine, e.duree_app
		FROM trafic_web_erreur e JOIN machines m ON m.id = e.machine_id WHERE e.t >= ?`
	args := []any{depuis.UnixMilli()}
	if machine > 0 {
		q += ` AND e.machine_id = ?`
		args = append(args, machine)
	}
	if site != "" {
		q += ` AND e.site = ?`
		args = append(args, site)
	}
	q += ` ORDER BY e.t DESC LIMIT ?`
	args = append(args, lectureMaxErreurs)
	if err := parcourir(ctx, db, q, args, func(rows *sql.Rows) (bool, error) {
		var l LigneErreur
		if err := rows.Scan(&l.Machine, &l.T, &l.Site, &l.Methode, &l.Chemin, &l.Code, &l.Duree, &l.Octets, &l.Client, &l.Logiciel, &l.Origine, &l.DureeApp); err != nil {
			return false, err
		}
		if (permise != nil && !permise(l.Machine)) || (garde != nil && !garde(&l)) {
			return true, nil
		}
		out = append(out, l)
		return len(out) < limite, nil
	}); err != nil {
		return nil, 0, err
	}
	q = `SELECT m.nom, sum(p.n) FROM trafic_web_erreur_perdues p JOIN machines m ON m.id = p.machine_id WHERE p.heure >= ?`
	args = []any{depuis.Unix() / 3600 * 3600}
	if machine > 0 {
		q += ` AND p.machine_id = ?`
		args = append(args, machine)
	}
	err = parcourir(ctx, db, q+` GROUP BY m.nom`, args, func(rows *sql.Rows) (bool, error) {
		var nom string
		var n int
		if err := rows.Scan(&nom, &n); err != nil {
			return false, err
		}
		if permise == nil || permise(nom) {
			perdues += n
		}
		return true, nil
	})
	return out, perdues, err
}

// parcourir : lit les lignes d'une requête jusqu'à ce que f dise d'arrêter.
func parcourir(ctx context.Context, db *sql.DB, q string, args []any, f func(*sql.Rows) (bool, error)) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		suite, err := f(rows)
		if err != nil {
			return err
		}
		if !suite {
			break
		}
	}
	return rows.Err()
}

// EffacerErreurs : tout (réglage décoché, trafic web effacé).
func EffacerErreurs(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM trafic_web_erreur`); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM trafic_web_erreur_perdues`)
	return err
}
