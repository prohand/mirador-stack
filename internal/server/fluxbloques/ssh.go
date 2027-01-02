// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/heuresure"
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
	// Connexions en mémoire, pour ne compter qu'une fois un même essai.
	maxConnexionsSSH = 2000             // par génération (deux au plus : ~1 Mo)
	dureeConnexion   = 10 * time.Minute // plus longue attente d'un mot de passe par sshd
	margeFermeture   = 2 * time.Second  // entre deux lignes de fin d'une même connexion
)

// sshd écrit l'adresse à la fin de la ligne. Le nom d'utilisateur, avant, est
// choisi par l'inconnu (« x from 1.2.3.4 ») : l'expression est donc ancrée
// à la fin, et seule la dernière adresse compte.
//
// « Invalid user … » n'est pas lue : la même connexion se termine toujours par
// une des lignes ci-dessous. Un mot de passe refusé écrit deux lignes, l'essai
// (« Failed password … ») puis la fermeture : voir connexionSSH.
//
// « Disconnecting … » n'est lue que pour ce motif précis : les autres peuvent
// finir par un texte choisi par l'inconnu.
var reSSHRate = regexp.MustCompile(`^(?:Failed ([a-z/-]{1,40}) for .* from|(?:Connection (?:closed|reset) by|Disconnected from) (?:authenticating|invalid) user .*) ([0-9A-Fa-f:.]{2,45}) port ([0-9]{1,5})(?: ssh2)?(?: \[preauth\])?$`)

var reSSHTrop = regexp.MustCompile(`^Disconnecting (?:authenticating|invalid) user .* ([0-9A-Fa-f:.]{2,45}) port ([0-9]{1,5}): Too many authentication failures(?: \[preauth\])?$`)

// ligneSSH : ce que dit une ligne de sshd d'une connexion ratée.
type ligneSSH struct {
	adresse netip.Addr
	port    uint16
	essai   bool // un essai refusé (mot de passe, clé…)
	fin     bool // la connexion est finie
}

// LireSSHRate : adresse d'une connexion SSH ratée (ligne de sshd reçue d'un
// agent). Les conteneurs et les équipements lus par un collecteur sont
// laissés de côté : leur origine n'est pas sûre.
func LireSSHRate(l stockage.Ligne) (netip.Addr, bool) {
	x, ok := lireSSHRate(l)
	return x.adresse, ok
}

func lireSSHRate(l stockage.Ligne) (x ligneSSH, ok bool) {
	c := l.Champs
	if c["job"] != "journal" || c["collecteur"] != "" || c["container"] != "" {
		return x, false
	}
	// Unité systemd fixée par journald, si elle existe ; sinon (FreeBSD),
	// nom du programme.
	if u := c["unit"]; u != "" {
		if !strings.HasPrefix(u, "ssh") {
			return x, false
		}
	} else if !strings.HasPrefix(c["ident"], "sshd") {
		return x, false
	}
	var ip, port string
	if m := reSSHRate.FindStringSubmatch(l.Msg); m != nil {
		ip, port = m[2], m[3]
		// « none » : question posée d'office par le client avant son premier
		// essai, elle ne compte pas en plus de lui.
		x.essai, x.fin = m[1] != "" && m[1] != "none", m[1] == ""
	} else if m := reSSHTrop.FindStringSubmatch(l.Msg); m != nil {
		ip, port, x.fin = m[1], m[2], true
	} else {
		return x, false
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return x, false
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return x, false
	}
	x.adresse, x.port = a.Unmap(), uint16(p)
	return x, x.adresse.IsGlobalUnicast() && !x.adresse.IsPrivate()
}

// EchecsSSH : compteurs.
type EchecsSSH struct {
	DB         *sql.DB
	Journal    *slog.Logger
	Maintenant func() time.Time
	// Apres : appelée pour chaque connexion ratée (chronologie, SPEC § 352).
	Apres func(adresse, machine string, le time.Time)

	mu      sync.Mutex
	attente map[paire]int    // adresse, machine
	heures  map[heureSSH]int // totaux pas encore écrits (ssh_attaque.go)
	// Connexions vues récemment, en deux générations : la plus vieille est
	// oubliée quand l'autre est pleine et à chaque écriture (5 min).
	recentes, anciennes map[cleSSH]connexionSSH
}

// cleSSH : une connexion (machine, adresse et port de l'inconnu).
type cleSSH struct {
	machine string
	adresse netip.Addr
	port    uint16
}

// connexionSSH : ce qui est déjà compté d'une connexion. Chaque essai refusé
// compte ; la fermeture ne compte que s'il n'y a eu aucun essai (clé ou mot
// de passe non accepté par le serveur, client parti avant).
type connexionSSH struct {
	vue   int64 // dernière ligne (ms)
	essai int64 // dernier essai refusé (ms)
	fin   int64 // fermeture (ms)
	ferme bool
	// credit : comptée sans essai. Les lignes peuvent arriver dans le
	// désordre : le premier essai reçu ensuite prend cette place.
	credit bool
}

// compter : cette ligne (écrite à t, en ms) compte-t-elle ?
func (c *connexionSSH) compter(l ligneSSH, t int64) bool {
	// Port repris par une autre connexion.
	neuve := c.vue == 0 || max(t-c.vue, c.vue-t) > dureeConnexion.Milliseconds() ||
		c.ferme && (l.fin && t > c.fin+margeFermeture.Milliseconds() || !l.fin && t > c.fin)
	if neuve {
		*c = connexionSSH{}
	}
	avant := c.vue != 0
	c.vue = max(c.vue, t, 1)
	if l.essai {
		c.essai = max(c.essai, t)
		compte := !c.credit
		c.credit = false
		return compte
	}
	if l.fin && !(avant && t < c.essai) { // sinon : fermeture d'une connexion d'avant
		c.fin, c.ferme = max(c.fin, t), true
	}
	if avant {
		return false
	}
	c.credit = true
	return true
}

// NouveauxEchecsSSH crée la table au besoin (base flux.db).
func NouveauxEchecsSSH(ctx context.Context, db *sql.DB, journal *slog.Logger) (*EchecsSSH, error) {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ssh_echecs (
		jour INTEGER NOT NULL, ip TEXT NOT NULL, machine TEXT NOT NULL, n INTEGER NOT NULL,
		PRIMARY KEY (jour, ip, machine)) WITHOUT ROWID`)
	if err == nil {
		err = creerHeuresSSH(ctx, db, time.Now())
	}
	return &EchecsSSH{DB: db, Journal: journal, Maintenant: heuresure.Maintenant, attente: map[paire]int{}}, err
}

// Lignes : appelée avec les lignes de logs écrites.
func (e *EchecsSSH) Lignes(ls []stockage.Ligne) {
	for _, l := range ls {
		if x, ok := lireSSHRate(l); ok {
			k := paire{x.adresse.String(), l.Champs["host"]}
			e.mu.Lock()
			if !e.aCompter(x, k.b, l.T) {
				e.mu.Unlock()
				continue
			}
			if _, vu := e.attente[k]; vu || len(e.attente) < maxSSHAttente {
				e.attente[k]++
			}
			e.noterHeure(k.b, l.T)
			e.mu.Unlock()
			if e.Apres != nil {
				e.Apres(k.a, k.b, time.UnixMilli(l.T))
			}
		}
	}
}

// aCompter : pas déjà comptée par une autre ligne de la même connexion.
// Appelée avec mu tenu.
func (e *EchecsSSH) aCompter(x ligneSSH, machine string, t int64) bool {
	k := cleSSH{strings.Clone(machine), x.adresse, x.port}
	c, vue := e.recentes[k]
	if !vue {
		c = e.anciennes[k]
		if len(e.recentes) >= maxConnexionsSSH {
			e.vieillir()
		}
	}
	compte := c.compter(x, t)
	if e.recentes == nil {
		e.recentes = map[cleSSH]connexionSSH{}
	}
	e.recentes[k] = c
	return compte
}

func (e *EchecsSSH) vieillir() { e.anciennes, e.recentes = e.recentes, nil }

// Ecrire : ajoute les compteurs en attente à la base.
func (e *EchecsSSH) Ecrire(ctx context.Context) {
	e.mu.Lock()
	lot, heures := e.attente, e.heures
	e.attente, e.heures = map[paire]int{}, nil
	e.vieillir()
	e.mu.Unlock()
	if len(lot)+len(heures) == 0 {
		return
	}
	ctx, fin := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer fin()
	if err := e.ecrireLot(ctx, lot, heures); err != nil {
		e.Journal.Warn("connexions SSH ratées : écriture impossible", "erreur", err)
		e.mu.Lock() // réessayées au tour suivant
		for k, n := range lot {
			if _, vu := e.attente[k]; vu || len(e.attente) < maxSSHAttente {
				e.attente[k] += n
			}
		}
		if e.heures == nil {
			e.heures = map[heureSSH]int{}
		}
		for k, n := range heures {
			if _, vu := e.heures[k]; vu || len(e.heures) < maxSSHAttente {
				e.heures[k] += n
			}
		}
		e.mu.Unlock()
	}
}

func (e *EchecsSSH) ecrireLot(ctx context.Context, lot map[paire]int, heures map[heureSSH]int) error {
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
	if err := ecrireHeuresSSH(ctx, tx, heures); err != nil {
		return err
	}
	return tx.Commit()
}

// Nettoyer : 7 jours, et les plus gros de chaque jour seulement.
func (e *EchecsSSH) Nettoyer(ctx context.Context) {
	t := e.Maintenant()
	vieux := heuresure.PourPurger(t)
	_, err := e.DB.ExecContext(ctx, `DELETE FROM ssh_echecs WHERE jour < ?`, vieux.Add(-dureeIP-24*time.Hour).Unix())
	_, e3 := e.DB.ExecContext(ctx, `DELETE FROM ssh_heures WHERE heure < ? AND machine != ''`, vieux.Unix()-garderSSHHeures)
	err = errors.Join(err, e3)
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

// ChaqueVue : chaque adresse, une fois par jour et par machine, depuis debut
// (jours entiers) ; max lignes au plus (SPEC § 515).
func (e *EchecsSSH) ChaqueVue(ctx context.Context, debut time.Time, max int, f func(jour int64, ip, machine string)) error {
	rows, err := e.DB.QueryContext(ctx, `SELECT jour, ip, machine FROM ssh_echecs WHERE jour >= ? ORDER BY jour DESC LIMIT ?`,
		debut.Unix()/secondesDuJour*secondesDuJour, max)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var jour int64
		var ip, machine string
		if err := rows.Scan(&jour, &ip, &machine); err != nil {
			return err
		}
		f(jour, ip, machine)
	}
	return rows.Err()
}
