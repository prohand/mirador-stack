// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"mirador-stack/internal/protocole"
)

// Coupures d'envoi (SPEC § 195) : reçues de l'agent quand la liaison
// revient, gardées 30 jours (100 par machine), montrées sur la fiche
// machine avec leur cause.

const (
	gardeCoupures       = 30 * 24 * time.Hour
	coupuresParMachine  = 100
	toleranceHeureAgent = 30 * time.Second // en deçà, l'heure de l'agent est gardée telle quelle
)

// CoupureEnvoi : une coupure notée (heures du serveur).
type CoupureEnvoi struct {
	Debut, Fin time.Time
	Causes     []string // codes du protocole (protocole.Cause…)
	HTTP       int
	Echecs     int
}

func (f *Flotte) recevoirCoupures(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	var c protocole.Coupures
	if err := lireJSON(r, &c); err != nil {
		erreur(w, http.StatusBadRequest, "coupures illisibles")
		return
	}
	maintenant := f.opt.Maintenant()
	if len(c.Coupures) == 0 || len(c.Coupures) > protocole.MaxCoupures {
		erreur(w, http.StatusBadRequest, "coupures invalides")
		return
	}
	// Horloge de l'agent décalée (mesurée à chaque envoi de métriques) :
	// heures ramenées à celles du serveur, comme ses données.
	var decalage time.Duration
	if d, ok := f.opt.Ingestion.Decalage(m.ID); ok && (d > toleranceHeureAgent || d < -toleranceHeureAgent) {
		decalage = d
	}
	// Une coupure invalide (trop longue, trop vieille…) n'emporte pas les
	// autres : elles sont notées, puis la réponse reste 400. L'agent oublie
	// alors tout l'envoi (revue du 02/01).
	var invalide error
	bonnes := make([]protocole.Coupure, 0, len(c.Coupures))
	for i := range c.Coupures {
		e := &c.Coupures[i]
		e.Debut -= int64(decalage / time.Second)
		e.Fin -= int64(decalage / time.Second)
		if err := e.Valider(maintenant); err != nil {
			invalide = err
			continue
		}
		bonnes = append(bonnes, *e)
	}
	nouvelles, err := noterCoupures(r.Context(), f.opt.DB, m.ID, bonnes, maintenant)
	if err != nil {
		f.opt.Journal.Error("coupures non notées", "machine", m.Nom, "erreur", err)
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	// Une ligne par envoi, et seulement pour ce qui est nouveau (SPEC § 320).
	if n := len(nouvelles); n > 0 {
		e := nouvelles[n-1]
		f.opt.Journal.Info("coupure d'envoi signalée par l'agent", "machine", m.Nom, "nouvelles", n,
			"debut", time.Unix(e.Debut, 0).Format(time.DateTime), "duree", (time.Duration(e.Fin-e.Debut) * time.Second).String(),
			"causes", strings.Join(e.Causes, ","))
	}
	if invalide != nil {
		erreur(w, http.StatusBadRequest, "coupure invalide : "+invalide.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// NoterCoupures : écrit les coupures (une coupure déjà reçue est ignorée)
// et fait le ménage de la machine (30 jours, 100 lignes au plus).
func NoterCoupures(ctx context.Context, db *sql.DB, machine int64, liste []protocole.Coupure, t time.Time) error {
	_, err := noterCoupures(ctx, db, machine, liste, t)
	return err
}

// noterCoupures : NoterCoupures, et celles qui n'étaient pas déjà notées.
func noterCoupures(ctx context.Context, db *sql.DB, machine int64, liste []protocole.Coupure, t time.Time) ([]protocole.Coupure, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }() // sans effet après Commit
	var nouvelles []protocole.Coupure
	for _, e := range liste {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO coupures_envoi(machine_id, debut, fin, causes, http, echecs)
			VALUES (?, ?, ?, ?, ?, ?)`, machine, e.Debut, e.Fin, strings.Join(e.Causes, ","), e.HTTP, e.Echecs)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			nouvelles = append(nouvelles, e)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM coupures_envoi WHERE machine_id = ? AND (fin < ? OR id NOT IN (
		SELECT id FROM coupures_envoi WHERE machine_id = ? ORDER BY fin DESC, id DESC LIMIT ?))`,
		machine, t.Add(-gardeCoupures).Unix(), machine, coupuresParMachine); err != nil {
		return nil, err
	}
	return nouvelles, tx.Commit()
}

// ListerCoupures : coupures d'une machine finies depuis debut, les plus
// récentes d'abord.
func ListerCoupures(ctx context.Context, db *sql.DB, machine int64, debut time.Time, max int) ([]CoupureEnvoi, error) {
	rows, err := db.QueryContext(ctx, `SELECT debut, fin, causes, http, echecs FROM coupures_envoi
		WHERE machine_id = ? AND fin >= ? ORDER BY debut DESC LIMIT ?`, machine, debut.Unix(), max)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // lecture seule
	var out []CoupureEnvoi
	for rows.Next() {
		var c CoupureEnvoi
		var d, fin int64
		var causes string
		if err := rows.Scan(&d, &fin, &causes, &c.HTTP, &c.Echecs); err != nil {
			return nil, err
		}
		c.Debut, c.Fin = time.Unix(d, 0), time.Unix(fin, 0)
		for _, x := range strings.Split(causes, ",") {
			if protocole.CausesConnues[x] { // base relue : rien d'inattendu affiché
				c.Causes = append(c.Causes, x)
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
