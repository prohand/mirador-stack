// SPDX-License-Identifier: GPL-3.0-or-later

package taches

import (
	"context"
	"database/sql"
	"time"
)

// Place de l'historique (SPEC § 307). Les noms des tâches viennent des
// machines : sans limite, une seule pouvait remplir le disque avec des tâches
// inventées. Chaque machine qui envoie (agent, ou collecteur pour tous ses
// équipements) a sa propre place ; au-delà, ses tâches non suivies les plus
// anciennes sont effacées. Jamais celles d'une autre, ni une tâche suivie.
const (
	maxTachesEmetteur = 2000     // tâches différentes (parc réel : 20 à 60 par machine)
	maxOctetsEmetteur = 20 << 20 // 20 Mio ≈ 130 000 exécutions ordinaires
	octetsParLigne    = 100      // une ligne sans son nom ni son détail
	maxNomVM          = 128      // identifiant de VM plus long : pas noté
	// toleranceFin : fin d'exécution plus loin dans le futur : refusée. Elle
	// ne serait jamais effacée par OubliApres.
	toleranceFin = 24 * time.Hour
)

type placePrise struct{ taches, octets int }

func (p placePrise) pleine() bool {
	return p.taches > maxTachesEmetteur || p.octets > maxOctetsEmetteur
}

const colonnesPlace = `COUNT(DISTINCT cle), COALESCE(SUM(length(CAST(cle AS BLOB)) + length(CAST(vms AS BLOB)) + ?), 0) FROM taches_executions`

// lirePlaces : place prise par chaque émetteur (une lecture de la table, au
// premier besoin ; ensuite le compte est tenu en mémoire).
func lirePlaces(ctx context.Context, db *sql.DB) (map[string]placePrise, error) {
	rows, err := db.QueryContext(ctx, `SELECT emetteur, `+colonnesPlace+` WHERE emetteur != '' GROUP BY emetteur`, octetsParLigne)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]placePrise{}
	for rows.Next() {
		var e string
		var p placePrise
		if err := rows.Scan(&e, &p.taches, &p.octets); err != nil {
			return nil, err
		}
		out[e] = p
	}
	return out, rows.Err()
}

// compterPlace : ajoute une exécution au compte de l'émetteur et fait de la
// place s'il dépasse. Le compte en mémoire est un peu trop haut (lignes
// effacées par GardeesParTache) : il est relu avant d'effacer.
func (n *Noteur) compterPlace(ctx context.Context, db *sql.DB, emetteur string, nouvelle bool, octets int, suivie func(string) bool) error {
	n.mu.Lock()
	places := n.places
	n.mu.Unlock()
	if places == nil {
		lues, err := lirePlaces(ctx, db)
		if err != nil {
			return err
		}
		n.mu.Lock()
		n.places = lues
		n.mu.Unlock()
		if !lues[emetteur].pleine() {
			return nil // l'exécution qui vient d'être écrite est déjà comptée
		}
	} else {
		n.mu.Lock()
		p := n.places[emetteur]
		p.octets += octets
		if nouvelle {
			p.taches++
		}
		n.places[emetteur] = p
		n.mu.Unlock()
		if !p.pleine() {
			return nil
		}
	}
	var p placePrise
	if err := db.QueryRowContext(ctx, `SELECT `+colonnesPlace+` WHERE emetteur = ?`, octetsParLigne, emetteur).Scan(&p.taches, &p.octets); err != nil {
		return err
	}
	if p.pleine() {
		if err := n.faireDeLaPlace(ctx, db, emetteur, &p, suivie); err != nil {
			return err
		}
	}
	n.mu.Lock()
	n.places[emetteur] = p
	n.mu.Unlock()
	return nil
}

// faireDeLaPlace efface les tâches de l'émetteur dont la dernière exécution
// est la plus ancienne, jusqu'à 90 % de sa place.
func (n *Noteur) faireDeLaPlace(ctx context.Context, db *sql.DB, emetteur string, p *placePrise, suivie func(string) bool) error {
	type tache struct {
		cle    string
		octets int
	}
	var effacer []tache
	reste := *p
	err := func() error {
		rows, err := db.QueryContext(ctx, `SELECT cle, SUM(length(CAST(cle AS BLOB)) + length(CAST(vms AS BLOB)) + ?) FROM taches_executions
			WHERE emetteur = ? GROUP BY cle ORDER BY MAX(fin), cle`, octetsParLigne, emetteur)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() && (reste.taches > maxTachesEmetteur*9/10 || reste.octets > maxOctetsEmetteur/10*9) {
			var t tache
			if err := rows.Scan(&t.cle, &t.octets); err != nil {
				return err
			}
			if suivie != nil && suivie(t.cle) {
				continue
			}
			effacer = append(effacer, t)
			reste.taches--
			reste.octets -= t.octets
		}
		return rows.Err()
	}()
	if err != nil || len(effacer) == 0 {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for _, t := range effacer {
		if _, err := tx.ExecContext(ctx, `DELETE FROM taches_executions WHERE cle = ? AND emetteur = ?`, t.cle, emetteur); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	n.mu.Lock()
	for _, t := range effacer {
		delete(n.vues, t.cle)
	}
	n.mu.Unlock()
	*p = reste
	return nil
}
