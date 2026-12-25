// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/stockage"
)

// Connexions SSH ratées par adresse (SPEC § 328) : lues dans les lignes de
// sshd déjà reçues des agents, comptées par jour dans flux.db (7 jours). Un
// administrateur peut ensuite bloquer ces adresses (liste de blocage).
const (
	maxSSHAttente  = 2000 // couples adresse et machine entre deux écritures
	garderSSHJour  = 5000 // couples gardés par jour, les plus gros
	ecritureSSH    = 5 * time.Minute
	secondesDuJour = 86400
)

// sshd écrit l'adresse à la fin de la ligne. Le nom d'utilisateur, avant, est
// choisi par l'inconnu (« x from 1.2.3.4 ») : l'expression est donc ancrée
// à la fin, et seule la dernière adresse compte.
//
// Une tentative ne compte qu'une fois : « Invalid user … » n'est pas lue, la
// même connexion se termine toujours par une des lignes ci-dessous.
var reSSHRate = regexp.MustCompile(`^(?:Failed [a-z/-]{1,40} for .* from|(?:Connection (?:closed|reset) by|Disconnected from) (?:authenticating|invalid) user .*) ([0-9A-Fa-f:.]{2,45}) port [0-9]{1,5}(?: ssh2)?(?: \[preauth\])?$`)

// LireSSHRate : adresse d'une connexion SSH ratée (ligne de sshd reçue d'un
// agent). Les conteneurs et les équipements lus par un collecteur sont
// laissés de côté : leur origine n'est pas sûre.
func LireSSHRate(l stockage.Ligne) (netip.Addr, bool) {
	c := l.Champs
	if c["job"] != "journal" || c["collecteur"] != "" || c["container"] != "" {
		return netip.Addr{}, false
	}
	// Unité systemd fixée par journald, si elle existe ; sinon (FreeBSD),
	// nom du programme.
	if u := c["unit"]; u != "" {
		if !strings.HasPrefix(u, "ssh") {
			return netip.Addr{}, false
		}
	} else if !strings.HasPrefix(c["ident"], "sshd") {
		return netip.Addr{}, false
	}
	m := reSSHRate.FindStringSubmatch(l.Msg)
	if m == nil {
		return netip.Addr{}, false
	}
	a, err := netip.ParseAddr(m[1])
	if err != nil {
		return netip.Addr{}, false
	}
	a = a.Unmap()
	return a, a.IsGlobalUnicast() && !a.IsPrivate()
}

// EchecsSSH : compteurs.
type EchecsSSH struct {
	DB         *sql.DB
	Journal    *slog.Logger
	Maintenant func() time.Time
	// Apres : appelée pour chaque connexion ratée (chronologie, SPEC § 352).
	Apres func(adresse, machine string, le time.Time)

	mu      sync.Mutex
	attente map[paire]int // adresse, machine
}

// NouveauxEchecsSSH crée la table au besoin (base flux.db).
func NouveauxEchecsSSH(ctx context.Context, db *sql.DB, journal *slog.Logger) (*EchecsSSH, error) {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ssh_echecs (
		jour INTEGER NOT NULL, ip TEXT NOT NULL, machine TEXT NOT NULL, n INTEGER NOT NULL,
		PRIMARY KEY (jour, ip, machine)) WITHOUT ROWID`)
	return &EchecsSSH{DB: db, Journal: journal, Maintenant: time.Now, attente: map[paire]int{}}, err
}

// Lignes : appelée avec les lignes de logs écrites.
func (e *EchecsSSH) Lignes(ls []stockage.Ligne) {
	for _, l := range ls {
		if a, ok := LireSSHRate(l); ok {
			k := paire{a.String(), l.Champs["host"]}
			e.mu.Lock()
			if _, vu := e.attente[k]; vu || len(e.attente) < maxSSHAttente {
				e.attente[k]++
			}
			e.mu.Unlock()
			if e.Apres != nil {
				e.Apres(k.a, k.b, time.UnixMilli(l.T))
			}
		}
	}
}

// Ecrire : ajoute les compteurs en attente à la base.
func (e *EchecsSSH) Ecrire(ctx context.Context) {
	e.mu.Lock()
	lot := e.attente
	e.attente = map[paire]int{}
	e.mu.Unlock()
	if len(lot) == 0 {
		return
	}
	ctx, fin := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer fin()
	if err := e.ecrireLot(ctx, lot); err != nil {
		e.Journal.Warn("connexions SSH ratées : écriture impossible", "erreur", err)
		e.mu.Lock() // réessayées au tour suivant
		for k, n := range lot {
			if _, vu := e.attente[k]; vu || len(e.attente) < maxSSHAttente {
				e.attente[k] += n
			}
		}
		e.mu.Unlock()
	}
}

func (e *EchecsSSH) ecrireLot(ctx context.Context, lot map[paire]int) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	jour := e.Maintenant().Unix() / secondesDuJour * secondesDuJour
	for k, n := range lot {
		if _, err := tx.ExecContext(ctx, `INSERT INTO ssh_echecs (jour, ip, machine, n) VALUES (?, ?, ?, ?)
			ON CONFLICT (jour, ip, machine) DO UPDATE SET n = n + excluded.n`, jour, k.a, k.b, n); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Nettoyer : 7 jours, et les plus gros de chaque jour seulement.
func (e *EchecsSSH) Nettoyer(ctx context.Context) {
	t := e.Maintenant()
	_, err := e.DB.ExecContext(ctx, `DELETE FROM ssh_echecs WHERE jour < ?`, t.Add(-dureeIP-24*time.Hour).Unix())
	for i := range int64(2) { // aujourd'hui et hier : les autres jours ne bougent plus
		jour := (t.Unix()/secondesDuJour - i) * secondesDuJour
		_, e2 := e.DB.ExecContext(ctx, `DELETE FROM ssh_echecs WHERE jour = ?1 AND (ip, machine) IN (
			SELECT ip, machine FROM ssh_echecs WHERE jour = ?1 ORDER BY n DESC, ip, machine LIMIT -1 OFFSET ?2)`, jour, garderSSHJour)
		err = errors.Join(err, e2)
	}
	if err != nil {
		e.Journal.Warn("connexions SSH ratées : nettoyage impossible", "erreur", err)
	}
}

// Boucle : écriture toutes les 5 min et à l'arrêt, nettoyage toutes les heures.
func (e *EchecsSSH) Boucle(ctx context.Context) {
	t := time.NewTicker(ecritureSSH)
	defer t.Stop()
	for n := 0; ; n++ {
		select {
		case <-ctx.Done():
			e.Ecrire(ctx)
			return
		case <-t.C:
			e.Ecrire(ctx)
			if n%12 == 0 {
				e.Nettoyer(ctx)
			}
		}
	}
}

// CompteSSH : connexions ratées d'une adresse.
type CompteSSH struct {
	IP          string
	N, Machines int
	Exemple     string // une des machines
}

// Insistantes : adresses avec minN connexions ratées ou plus depuis debut
// (jours entiers), les plus insistantes d'abord. ip : cette adresse seulement.
func (e *EchecsSSH) Insistantes(ctx context.Context, debut time.Time, minN, max int, ip string) ([]CompteSSH, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT ip, sum(n), count(DISTINCT machine), min(machine) FROM ssh_echecs
		WHERE jour >= ?1 AND (?2 = '' OR ip = ?2) GROUP BY ip HAVING sum(n) >= ?3 ORDER BY 2 DESC, 1 LIMIT ?4`,
		debut.Unix()/secondesDuJour*secondesDuJour, ip, minN, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CompteSSH
	for rows.Next() {
		var c CompteSSH
		if err := rows.Scan(&c.IP, &c.N, &c.Machines, &c.Exemple); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Echecs : connexions ratées depuis cette adresse sur tout le parc depuis
// debut (jours entiers), compteurs pas encore écrits compris (SPEC § 343).
func (e *EchecsSSH) Echecs(ctx context.Context, debut time.Time, ip string) (int, error) {
	var n int
	err := e.DB.QueryRowContext(ctx, `SELECT coalesce(sum(n), 0) FROM ssh_echecs WHERE jour >= ? AND ip = ?`,
		debut.Unix()/secondesDuJour*secondesDuJour, ip).Scan(&n)
	e.mu.Lock()
	defer e.mu.Unlock()
	for k, x := range e.attente {
		if k.a == ip {
			n += x
		}
	}
	return n, err
}
