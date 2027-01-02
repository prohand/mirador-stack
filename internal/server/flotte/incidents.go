// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"mirador-stack/internal/protocole"
)

// Erreurs de l'agent et du collecteur (SPEC § 559) : arrêts imprévus et
// tâches relancées seules, avec leur cause. Gardées 30 jours (100 par
// machine), montrées sur la fiche machine ; 3 arrêts en une heure font une
// alerte (règle AgentPlanteEnBoucle).
const (
	gardeIncidents      = 30 * 24 * time.Hour
	incidentsParMachine = 100
)

func (f *Flotte) recevoirMarche(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	var c protocole.Marche
	if err := lireJSONTaille(r, &c, tailleMarche); err != nil {
		erreur(w, http.StatusBadRequest, "message illisible")
		return
	}
	if len(c.Incidents) == 0 || len(c.Incidents) > protocole.MaxIncidents {
		erreur(w, http.StatusBadRequest, "message invalide")
		return
	}
	t := f.opt.Maintenant()
	// Horloge de l'agent décalée : heures ramenées à celles du serveur, comme
	// pour les coupures.
	decalage := int64(0)
	if d, ok := f.opt.Ingestion.Decalage(m.ID); ok && (d > toleranceHeureAgent || d < -toleranceHeureAgent) {
		decalage = int64(d / time.Second)
	}
	// Un arrêt invalide n'emporte pas les autres, comme pour les coupures.
	var invalide error
	bons := make([]protocole.Incident, 0, len(c.Incidents))
	for i := range c.Incidents {
		e := &c.Incidents[i]
		e.Le -= decalage
		if e.Repris != 0 {
			e.Repris -= decalage
		}
		if err := e.Valider(t); err != nil {
			invalide = err
			continue
		}
		bons = append(bons, *e)
	}
	nouveaux, err := NoterIncidents(r.Context(), f.opt.DB, m.ID, bons, t)
	if err != nil {
		f.opt.Journal.Error("erreurs de l'agent non notées", "machine", m.Nom, "erreur", err)
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	for _, e := range nouveaux {
		f.opt.Journal.Warn("erreur signalée par l'agent", "machine", m.Nom, "cause", e.Cause, "tache", e.Tache, "detail", e.Detail,
			"le", time.Unix(e.Le, 0).Format(time.DateTime))
	}
	if invalide != nil {
		erreur(w, http.StatusBadRequest, "message invalide : "+invalide.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// tailleMarche : 20 incidents aux textes les plus longs (4 octets par
// caractère au pire, échappés).
const tailleMarche = 64 << 10

// NoterIncidents écrit ce qui n'est pas déjà connu, le rend, et fait le
// ménage de la machine.
func NoterIncidents(ctx context.Context, db *sql.DB, machine int64, liste []protocole.Incident, t time.Time) ([]protocole.Incident, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }() // sans effet après Commit
	var nouveaux []protocole.Incident
	for _, e := range liste {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incidents_agent(machine_id, cause, le, repris, tache, detail, version)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, machine, e.Cause, e.Le, e.Repris, e.Tache, e.Detail, e.Version)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			nouveaux = append(nouveaux, e)
		}
	}
	if len(nouveaux) == 0 {
		return nil, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM incidents_agent WHERE machine_id = ? AND (max(le, repris) < ? OR id NOT IN (
		SELECT id FROM incidents_agent WHERE machine_id = ? ORDER BY le DESC, id DESC LIMIT ?))`,
		machine, t.Add(-gardeIncidents).Unix(), machine, incidentsParMachine); err != nil {
		return nil, err
	}
	return nouveaux, tx.Commit()
}

// ListerIncidents : ceux d'une machine depuis debut, les plus récents d'abord.
func ListerIncidents(ctx context.Context, db *sql.DB, machine int64, debut time.Time, max int) ([]protocole.Incident, error) {
	rows, err := db.QueryContext(ctx, `SELECT cause, le, repris, tache, detail, version FROM incidents_agent
		WHERE machine_id = ? AND le >= ? ORDER BY le DESC, id DESC LIMIT ?`, machine, debut.Unix(), max)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // lecture seule
	var out []protocole.Incident
	for rows.Next() {
		var i protocole.Incident
		if err := rows.Scan(&i.Cause, &i.Le, &i.Repris, &i.Tache, &i.Detail, &i.Version); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// ArretsRecents : arrêts imprévus du programme (pas de la machine) depuis
// debut, par machine. Celles qui n'en ont pas n'y sont pas.
func ArretsRecents(ctx context.Context, db *sql.DB, debut time.Time) (map[int64]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT machine_id, count(*) FROM incidents_agent
		WHERE repris >= ? AND cause IN (?, ?) GROUP BY machine_id`, debut.Unix(), protocole.IncidentErreur, protocole.IncidentInconnu)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // lecture seule
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
