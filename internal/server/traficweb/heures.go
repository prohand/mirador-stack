// SPDX-License-Identifier: GPL-3.0-or-later

package traficweb

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"sort"
	"strings"
	"time"

	"mirador-stack/internal/protocole"
)

// Classements horaires (SPEC § 219, lot 3) : rangés dans SQLite (migration
// 0059), pas dans la base des métriques : des milliers de chemins et
// d'adresses différents y feraient des milliers de séries.
//
// Par machine, heure et site : 20 chemins, 20 clients, 20 logiciels,
// 20 codes et 20 pays au plus (calculés à la réception, sur les 50
// clients envoyés). Gardé GardeHeures (30 jours).

// Durées et bornes.
const (
	GardeHeures = 30 * 24 * time.Hour
	ParListe    = 20
	// AgeMaxHeure : une heure plus vieille est refusée (l'agent garde 24 h
	// en attente ; marge pour l'envoi).
	AgeMaxHeure = 26 * time.Hour
	// MaxSitesHeure : sites gardés par machine et par heure (SPEC § 303). Un
	// agent en envoie 62 au plus ; au-delà, les nouveaux sont ignorés.
	MaxSitesHeure = 100
)

// Listes en base (entier : moins de place que le texte).
const (
	ListeChemins = iota
	ListeClients
	ListeLogiciels
	ListeCodes
	ListePays
	nbListes
)

// ErrHeure : heure pas encore finie ou trop vieille.
var ErrHeure = errors.New("heure pas finie ou trop vieille")

// VerifierHeure : heure finie (avec 5 min de marge d'horloge) et de moins
// de 26 h.
func VerifierHeure(heure int64, t time.Time) error {
	if heure+3600 > t.Add(5*time.Minute).Unix() || heure < t.Add(-AgeMaxHeure).Unix() {
		return ErrHeure
	}
	return nil
}

// Jour : minuit (fuseau loc) du jour d'une heure.
func Jour(heure int64, loc *time.Location) int64 {
	t := time.Unix(heure, 0).In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).Unix()
}

// EnregistrerHeure : range les classements reçus d'une machine (déjà
// validés), et les ajoute au cumul du jour (fuseau loc). Une heure
// renvoyée (réponse perdue) remplace la précédente, cumul compris.
// pays : code pays d'une adresse ("" : inconnu) ; nil : GeoIP coupée.
func EnregistrerHeure(ctx context.Context, db *sql.DB, machine int64, h *protocole.TraficWebHeure, pays func(netip.Addr) string, loc *time.Location) error {
	if loc == nil {
		loc = time.Local
	}
	jour := Jour(h.Heure, loc)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // sans effet après Commit
	// Deux noms rendus identiques par le nettoyage : additionnés.
	ins, err := tx.PrepareContext(ctx, `INSERT INTO trafic_web_heure(sh, liste, nom, n, e4xx) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(sh, liste, nom) DO UPDATE SET n = n + excluded.n, e4xx = e4xx + excluded.e4xx`)
	if err != nil {
		return err
	}
	defer ins.Close()
	cumul, err := tx.PrepareContext(ctx, `INSERT INTO trafic_web_jour(machine_id, jour, site, serveur, liste, nom, n, e4xx) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(jour, machine_id, site, serveur, liste, nom) DO UPDATE SET n = n + excluded.n, e4xx = e4xx + excluded.e4xx`)
	if err != nil {
		return err
	}
	defer cumul.Close()
	for _, s := range h.Sites {
		// Heure renvoyée : l'ancienne est d'abord retirée du cumul du jour,
		// puis effacée (ses classements partent avec sa ligne).
		if _, err := tx.ExecContext(ctx, `UPDATE trafic_web_jour AS j SET n = j.n - h.n, e4xx = j.e4xx - h.e4xx
			FROM trafic_web_heure AS h JOIN trafic_web_heure_site AS s ON s.id = h.sh
			WHERE s.machine_id = ? AND s.heure = ? AND s.site = ? AND s.serveur = ? AND j.jour = ?
				AND j.machine_id = s.machine_id AND j.site = s.site AND j.serveur = s.serveur AND j.liste = h.liste AND j.nom = h.nom`,
			machine, h.Heure, s.Site, s.Serveur, jour); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM trafic_web_heure_site WHERE machine_id = ? AND heure = ? AND site = ? AND serveur = ?`,
			machine, h.Heure, s.Site, s.Serveur); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM trafic_web_jour WHERE machine_id = ? AND jour = ? AND site = ? AND serveur = ? AND n <= 0`,
			machine, jour, s.Site, s.Serveur); err != nil {
			return err
		}
		var sites int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM trafic_web_heure_site WHERE machine_id = ? AND heure = ?`,
			machine, h.Heure).Scan(&sites); err != nil {
			return err
		}
		if sites >= MaxSitesHeure {
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO trafic_web_heure_site(machine_id, heure, site, serveur, requetes) VALUES (?, ?, ?, ?, ?)`,
			machine, h.Heure, s.Site, s.Serveur, s.Requetes)
		if err != nil {
			return err
		}
		sh, err := res.LastInsertId()
		if err != nil {
			return err
		}
		listes := [nbListes][]protocole.DirectCompte{ListeChemins: s.Chemins, ListeLogiciels: s.Logiciels, ListeCodes: s.Codes}
		if !s.PaysSeulement {
			listes[ListeClients] = s.Clients
		}
		if pays != nil {
			listes[ListePays] = paysDe(s.Clients, pays)
		}
		for liste, l := range listes {
			if len(l) > ParListe {
				l = l[:ParListe]
			}
			for _, c := range l {
				if _, err := ins.ExecContext(ctx, sh, liste, c.Nom, c.N, c.E4xx); err != nil {
					return err
				}
				if _, err := cumul.ExecContext(ctx, machine, jour, s.Site, s.Serveur, liste, c.Nom, c.N, c.E4xx); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

// paysDe : requêtes par pays, d'après les clients envoyés (adresses
// privées et inconnues écartées), du plus grand au plus petit.
func paysDe(clients []protocole.DirectCompte, pays func(netip.Addr) string) []protocole.DirectCompte {
	par := map[string]*protocole.DirectCompte{}
	for _, c := range clients {
		a, ok := protocole.AdresseClient(c.Nom)
		if !ok || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
			continue
		}
		code := pays(a)
		if len(code) != 2 {
			continue
		}
		x := par[code]
		if x == nil {
			x = &protocole.DirectCompte{Nom: code}
			par[code] = x
		}
		x.N += c.N
		x.E4xx += c.E4xx
	}
	out := make([]protocole.DirectCompte, 0, len(par))
	for _, x := range par {
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Nom < out[j].Nom
	})
	return out
}

// Classement : une entrée sur la période lue.
type Classement struct {
	Nom     string
	N, E4xx int64
}

// ClassementsPeriode : les classements additionnés sur une période.
type ClassementsPeriode struct {
	Listes [nbListes][]Classement
	// Pays : tous les pays de la période (MaxPaysCarte au plus), pour la
	// carte du monde de la page Trafic web (SPEC § 242) ; Listes[ListePays]
	// n'en garde que les n premiers.
	Pays     []Classement
	Requetes int64 // requêtes comptées par les agents sur ces heures
	Heures   int   // heures reçues
	// Debut, Fin : première et dernière heure reçues (zéro : rien).
	Debut, Fin time.Time
}

// Vide : rien reçu sur la période.
func (c ClassementsPeriode) Vide() bool { return c.Heures == 0 }

// FiltreHeures : machines, site, serveur (vides : tous).
type FiltreHeures struct {
	Machine       int64
	Site, Serveur string
}

// LireHeures : les n premières entrées de chaque liste, sur les heures qui
// commencent dans [debut, fin[. Les entrées d'heures différentes sont
// additionnées (une entrée peut manquer d'une heure où elle n'était pas
// dans les 20 premières : les totaux sont des minimums).
func LireHeures(ctx context.Context, db *sql.DB, debut, fin time.Time, f FiltreHeures, n int) (ClassementsPeriode, error) {
	return lire(ctx, db, `trafic_web_heure AS h JOIN trafic_web_heure_site AS s ON s.id = h.sh`, `s.heure`, debut, fin, f, n)
}

// LireJours : comme LireHeures, d'après le cumul par jour : debut est un
// minuit (fuseau des cumuls) ; les jours qui commencent dans [debut, fin[.
func LireJours(ctx context.Context, db *sql.DB, debut, fin time.Time, f FiltreHeures, n int) (ClassementsPeriode, error) {
	return lire(ctx, db, `trafic_web_jour AS s`, `s.jour`, debut, fin, f, n)
}

// MaxPaysCarte : pays lus pour la carte (il y en a moins de 250).
const MaxPaysCarte = 300

// filtreHeures : machine, site, serveur (colonnes de l'alias s).
const filtreHeures = `(? = 0 OR s.machine_id = ?) AND (? = '' OR s.site = ?) AND (? = '' OR s.serveur = ?)`

// lire : source et colonne de temps données par l'appelant (constantes).
func lire(ctx context.Context, db *sql.DB, source, colonne string, debut, fin time.Time, f FiltreHeures, n int) (ClassementsPeriode, error) {
	var c ClassementsPeriode
	args := []any{debut.Unix(), fin.Unix(), f.Machine, f.Machine, f.Site, f.Site, f.Serveur, f.Serveur}
	var mini, maxi sql.NullInt64
	// Totaux : toujours par heure (une ligne par site et par heure).
	if err := db.QueryRowContext(ctx, `SELECT coalesce(sum(requetes), 0), count(DISTINCT heure), min(heure), max(heure)
		FROM trafic_web_heure_site AS s WHERE heure >= ? AND heure < ? AND `+filtreHeures, args...).Scan(&c.Requetes, &c.Heures, &mini, &maxi); err != nil {
		return c, err
	}
	if c.Heures == 0 {
		return c, nil
	}
	c.Debut, c.Fin = time.Unix(mini.Int64, 0), time.Unix(maxi.Int64+3600, 0)
	// #nosec G202 -- source, colonne et filtreHeures : constantes du paquet ; valeurs en paramètres
	rows, err := db.QueryContext(ctx, `SELECT liste, nom, t, e FROM (
			SELECT liste, nom, sum(n) AS t, sum(e4xx) AS e,
				row_number() OVER (PARTITION BY liste ORDER BY sum(n) DESC, nom) AS rang
			FROM `+source+` WHERE `+colonne+` >= ? AND `+colonne+` < ? AND `+filtreHeures+` GROUP BY liste, nom)
		WHERE rang <= ? OR (liste = ? AND rang <= ?) ORDER BY liste, rang`, append(args, n, ListePays, MaxPaysCarte)...)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var liste int
		var x Classement
		if err := rows.Scan(&liste, &x.Nom, &x.N, &x.E4xx); err != nil {
			return c, err
		}
		if liste == ListePays {
			c.Pays = append(c.Pays, x)
			if len(c.Listes[liste]) >= n {
				continue // la carte les veut tous, le classement n premiers
			}
		}
		if liste >= 0 && liste < nbListes {
			c.Listes[liste] = append(c.Listes[liste], x)
		}
	}
	return c, rows.Err()
}

// MasquerClients : « Masquer aussi l'historique » (SPEC § 219.10) :
// adresses déjà gardées masquées (mode masquees) ou effacées (mode
// aucune), dans les heures et les cumuls. Renvoie le nombre de lignes
// horaires changées.
func MasquerClients(ctx context.Context, db *sql.DB, mode string) (int64, error) {
	if mode == AdressesAucune || mode == AdressesMasquees {
		if err := masquerAlertes(ctx, db, mode); err != nil {
			return 0, err
		}
	}
	switch mode {
	case AdressesAucune:
		if _, err := db.ExecContext(ctx, `DELETE FROM trafic_web_jour WHERE liste = ?`, ListeClients); err != nil {
			return 0, err
		}
		// Erreurs 5xx gardées 24 h (SPEC § 219.17) : adresses retirées.
		if _, err := db.ExecContext(ctx, `UPDATE trafic_web_erreur SET client = '' WHERE client != ''`); err != nil {
			return 0, err
		}
		res, err := db.ExecContext(ctx, `DELETE FROM trafic_web_heure WHERE liste = ?`, ListeClients)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	case AdressesMasquees:
	default:
		return 0, errors.New("réglage « adresses entières » : rien à masquer")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	// Correspondance ancienne → nouvelle adresse (vide : pas une adresse,
	// effacée), calculée ici, appliquée en une passe par table.
	rows, err := tx.QueryContext(ctx, `SELECT nom FROM trafic_web_heure WHERE liste = ? UNION SELECT nom FROM trafic_web_jour WHERE liste = ?
		UNION SELECT client FROM trafic_web_erreur WHERE client != ''`, ListeClients, ListeClients)
	if err != nil {
		return 0, err
	}
	var noms []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			_ = rows.Close()
			return 0, err
		}
		noms = append(noms, n)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS trafic_web_masque(ancien TEXT PRIMARY KEY, nouveau TEXT NOT NULL)`); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.trafic_web_masque`); err != nil {
		return 0, err
	}
	for _, n := range noms {
		m, ok := protocole.MasquerClient(n)
		if ok && m == n {
			continue // déjà masquée
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO temp.trafic_web_masque(ancien, nouveau) VALUES (?, ?)`, n, m); err != nil {
			return 0, err
		}
	}
	// Deux adresses du même bloc n'en font qu'une (additionnées).
	for _, q := range []string{
		`INSERT INTO trafic_web_heure(sh, liste, nom, n, e4xx)
			SELECT h.sh, h.liste, m.nouveau, h.n, h.e4xx FROM trafic_web_heure AS h JOIN temp.trafic_web_masque AS m ON m.ancien = h.nom
			WHERE h.liste = ? AND m.nouveau != ''
			ON CONFLICT(sh, liste, nom) DO UPDATE SET n = n + excluded.n, e4xx = e4xx + excluded.e4xx`,
		`INSERT INTO trafic_web_jour(machine_id, jour, site, serveur, liste, nom, n, e4xx)
			SELECT j.machine_id, j.jour, j.site, j.serveur, j.liste, m.nouveau, j.n, j.e4xx FROM trafic_web_jour AS j JOIN temp.trafic_web_masque AS m ON m.ancien = j.nom
			WHERE j.liste = ? AND m.nouveau != ''
			ON CONFLICT(jour, machine_id, site, serveur, liste, nom) DO UPDATE SET n = n + excluded.n, e4xx = e4xx + excluded.e4xx`,
		`DELETE FROM trafic_web_jour WHERE liste = ? AND nom IN (SELECT ancien FROM temp.trafic_web_masque)`,
	} {
		if _, err := tx.ExecContext(ctx, q, ListeClients); err != nil {
			return 0, err
		}
	}
	// Erreurs 5xx gardées 24 h (SPEC § 219.17) : masquées de même.
	if _, err := tx.ExecContext(ctx, `UPDATE trafic_web_erreur SET client = (SELECT nouveau FROM temp.trafic_web_masque WHERE ancien = client)
		WHERE client IN (SELECT ancien FROM temp.trafic_web_masque)`); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM trafic_web_heure WHERE liste = ? AND nom IN (SELECT ancien FROM temp.trafic_web_masque)`, ListeClients)
	if err != nil {
		return 0, err
	}
	total, _ := res.RowsAffected()
	// Table temporaire : propre à la connexion, retirée avant de la rendre.
	if _, err := tx.ExecContext(ctx, `DROP TABLE temp.trafic_web_masque`); err != nil {
		return 0, err
	}
	return total, tx.Commit()
}

// masquerAlertes : adresses des visiteurs dans les alertes « Balayage d'un
// site web » finies et dans leurs messages gardés (SPEC § 313). Une alerte en
// cours garde la sienne (c'est son identité) : elle finit quand l'agent
// applique le réglage.
func masquerAlertes(ctx context.Context, db *sql.DB, mode string) error {
	type alerte struct {
		id                      int64
		etq, resume, desc, brut string
	}
	rows, err := db.QueryContext(ctx, `SELECT id, etiquettes, resume, description FROM alertes WHERE regle = 'TraficWebScan' AND etat = 'resolue'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var l []alerte
	for rows.Next() {
		var a alerte
		if err := rows.Scan(&a.id, &a.etq, &a.resume, &a.desc); err != nil {
			return err
		}
		var m map[string]string
		if json.Unmarshal([]byte(a.etq), &m) != nil {
			continue
		}
		a.brut = m["adresse"]
		n := cmp.Or(ClientSelon(mode, a.brut), "-")
		if a.brut == "" || n == a.brut {
			continue
		}
		m["adresse"] = n
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		a.etq = string(b)
		a.resume, a.desc = strings.ReplaceAll(a.resume, a.brut, n), strings.ReplaceAll(a.desc, a.brut, n)
		l = append(l, a)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	vues := map[string]bool{}
	for _, a := range l {
		if _, err := tx.ExecContext(ctx, `UPDATE alertes SET etiquettes = ?, resume = ?, description = ? WHERE id = ?`, a.etq, a.resume, a.desc, a.id); err != nil {
			return err
		}
		if vues[a.brut] {
			continue
		}
		vues[a.brut] = true
		n := cmp.Or(ClientSelon(mode, a.brut), "-")
		if _, err := tx.ExecContext(ctx, `UPDATE envois SET texte = replace(texte, ?1, ?2), groupe = replace(groupe, ?1, ?2)
			WHERE instr(texte, ?1) > 0 OR instr(groupe, ?1) > 0`, a.brut, n); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EffacerHeures : « Effacer les données du trafic web » (5xx gardées 24 h
// comprises, SPEC § 219.17).
func EffacerHeures(ctx context.Context, db *sql.DB) error {
	for _, q := range []string{`DELETE FROM trafic_web_heure`, `DELETE FROM trafic_web_heure_site`, `DELETE FROM trafic_web_jour`,
		`DELETE FROM trafic_web_erreur`, `DELETE FROM trafic_web_erreur_perdues`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}
