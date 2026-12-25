// SPDX-License-Identifier: GPL-3.0-or-later

package cyber

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Événements de sécurité (SPEC § 352) : ce qui sert à la chronologie, aux
// suites suspectes et aux alertes. Regroupés par tranche de 10 minutes, en
// mémoire puis écrits une fois par minute.

// Types d'événement.
const (
	SSHOK       = "ssh_ok"       // connexion SSH réussie
	SSHRate     = "ssh_rate"     // connexions SSH ratées
	Sudo        = "sudo"         // commande lancée en root (nom du programme)
	SudoRefuse  = "sudo_refus"   // sudo refusé
	Entree      = "entree"       // connexion suspecte ; detail : raisons
	Horaire     = "horaire"      // connexion à une heure inhabituelle
	WebAttaque  = "web"          // requête d'attaque ; detail : genre, site, chemin
	WebServi    = "web_servi"    // fichier sensible demandé, et servi
	Sortie      = "sortie"       // connexion vers une adresse malveillante
	WinOK       = "win_ok"       // bureau à distance ouvert (Windows)
	WinRate     = "win_rate"     // connexions ratées (Windows)
	WinVerrou   = "win_verrou"   // compte verrouillé (Windows)
	JournalVide = "journal_vide" // journal de sécurité effacé (Windows)
)

// Bruyants : essais venus de l'extérieur, cachés d'abord dans la chronologie.
var Bruyants = map[string]bool{SSHRate: true, WebAttaque: true, WinRate: true}

const (
	trancheEvenements = 10 * time.Minute
	GardeEvenements   = 30 * 24 * time.Hour
	GardeBruyants     = 7 * 24 * time.Hour // essais ratés, attaques web
	gardeHabitudes    = 60 * 24 * time.Hour

	maxAttente     = 5000 // lignes en mémoire entre deux écritures
	maxParMachine  = 500  // lignes par jour, machine et type
	maxParType     = 2000 // lignes par jour et type, tout le parc
	maxTexteChamps = 200
)

// Evenement : une ligne (tranche de 10 minutes).
type Evenement struct {
	Type, Machine, Adresse, Compte, Detail string
	N                                      int
	Premier, Dernier                       time.Time
}

type cleEvenement struct {
	seau                                  int64
	typ, machine, adresse, compte, detail string
}

type compteEvenement struct {
	n                  int
	premiere, derniere int64
}

// Evenements : écrit et relit la table cyber_evenements.
type Evenements struct {
	DB      *sql.DB
	Journal *slog.Logger

	mu      sync.Mutex
	attente map[cleEvenement]compteEvenement
	perdus  int
}

func borner(s string) string {
	s = strings.ToValidUTF8(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s), "")
	if len(s) <= maxTexteChamps {
		return s
	}
	s = s[:maxTexteChamps]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// Noter : ajoute un événement (n : combien de fois).
func (e *Evenements) Noter(x Evenement) {
	if e == nil || x.Machine == "" {
		return
	}
	x.N = max(x.N, 1)
	le := x.Dernier.Unix()
	k := cleEvenement{le - le%int64(trancheEvenements/time.Second), x.Type, x.Machine, borner(x.Adresse), borner(x.Compte), borner(x.Detail)}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.attente == nil {
		e.attente = map[cleEvenement]compteEvenement{}
	}
	c, vu := e.attente[k]
	if !vu {
		if len(e.attente) >= maxAttente && Bruyants[x.Type] || len(e.attente) >= 2*maxAttente {
			e.perdus++
			return
		}
		c = compteEvenement{premiere: le, derniere: le}
	}
	c.n += x.N
	c.premiere, c.derniere = min(c.premiere, le), max(c.derniere, le)
	e.attente[k] = c
}

// Ecrire : vide la mémoire dans la base (chaque minute, et une dernière fois
// à l'arrêt du serveur). Écriture ratée : les événements reprennent leur
// place, pour la fois suivante (revue du 25/12 ; avant, ils étaient perdus).
func (e *Evenements) Ecrire(ctx context.Context, t time.Time) {
	if e == nil {
		return
	}
	e.mu.Lock()
	lot, perdus := e.attente, e.perdus
	e.attente, e.perdus = nil, 0
	e.mu.Unlock()
	if perdus > 0 {
		e.Journal.Warn("événements de sécurité : trop d'un coup, une partie oubliée", "nombre", perdus)
	}
	if len(lot) == 0 {
		return
	}
	if err := e.ecrire(ctx, lot, t); err != nil {
		e.remettre(lot)
		e.Journal.Warn("événements de sécurité non écrits, gardés pour la prochaine fois", "erreur", err)
	}
}

// remettre : lot pas écrit, joint à ce qui est arrivé depuis. Mêmes bornes que
// Noter : une base longtemps en panne ne remplit pas la mémoire.
func (e *Evenements) remettre(lot map[cleEvenement]compteEvenement) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.attente == nil {
		e.attente = make(map[cleEvenement]compteEvenement, len(lot))
	}
	for k, c := range lot {
		x, vu := e.attente[k]
		switch {
		case vu:
			c.n += x.n
			c.premiere, c.derniere = min(c.premiere, x.premiere), max(c.derniere, x.derniere)
		case len(e.attente) >= maxAttente && Bruyants[k.typ] || len(e.attente) >= 2*maxAttente:
			e.perdus++
			continue
		}
		e.attente[k] = c
	}
}

func (e *Evenements) ecrire(ctx context.Context, lot map[cleEvenement]compteEvenement, t time.Time) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	// Déjà écrit depuis minuit (UTC), par type et par machine.
	type couple struct{ typ, machine string }
	deja, parType := map[couple]int{}, map[string]int{}
	rows, err := tx.QueryContext(ctx, `SELECT type, machine, count(*) FROM cyber_evenements WHERE seau >= ? GROUP BY 1, 2`, t.Unix()/86400*86400)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c couple
		var n int
		if err := rows.Scan(&c.typ, &c.machine, &n); err != nil {
			_ = rows.Close()
			return err
		}
		deja[c] = n
		parType[c.typ] += n
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ajout, err := tx.PrepareContext(ctx, `INSERT INTO cyber_evenements(seau, type, machine, adresse, compte, detail, n, premiere, derniere)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO UPDATE SET n = n + excluded.n,
			premiere = min(premiere, excluded.premiere), derniere = max(derniere, excluded.derniere)`)
	if err != nil {
		return err
	}
	defer ajout.Close()
	reduites := map[cleEvenement]bool{} // lignes sans détail, comptées une fois
	for k, c := range lot {
		m := couple{k.typ, k.machine}
		// Trop de lignes aujourd'hui : le détail est retiré, puis l'adresse.
		// Le nombre reste juste, la base ne se remplit pas.
		if x, y := deja[m], parType[k.typ]; x >= maxParMachine || y >= maxParType {
			k.compte, k.detail = "", ""
			if x >= 2*maxParMachine || y >= 2*maxParType {
				k.adresse = ""
			}
		}
		if !reduites[k] {
			reduites[k] = true
			deja[m]++
			parType[k.typ]++
		}
		if _, err := ajout.ExecContext(ctx, k.seau, k.typ, k.machine, k.adresse, k.compte, k.detail, c.n, c.premiere, c.derniere); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Purger : ménage par âge (une fois par jour).
func Purger(ctx context.Context, db *sql.DB, t time.Time) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM cyber_evenements WHERE seau < ?`, t.Add(-GardeEvenements).Unix()); err != nil {
		return err
	}
	for typ := range Bruyants {
		if _, err := db.ExecContext(ctx, `DELETE FROM cyber_evenements WHERE type = ? AND seau < ?`, typ, t.Add(-GardeBruyants).Unix()); err != nil {
			return err
		}
	}
	_, err := db.ExecContext(ctx, `DELETE FROM ssh_habitudes WHERE jour < ?`, jourDe(t.Add(-gardeHabitudes)))
	return err
}

// Filtre : événements voulus (champs vides : tous).
type Filtre struct {
	Debut, Fin       time.Time
	Machine, Adresse string
	Types            []string
	SansBruit        bool
	Max              int
}

// Lister : les plus récents d'abord. Ce qui attend l'écriture (une minute au
// plus) n'y est pas encore.
func Lister(ctx context.Context, db *sql.DB, f Filtre) ([]Evenement, error) {
	q := `SELECT type, machine, adresse, compte, detail, n, premiere, derniere FROM cyber_evenements WHERE seau >= ? AND seau <= ?`
	debut := f.Debut.Unix()
	args := []any{debut - debut%int64(trancheEvenements/time.Second), f.Fin.Unix()}
	if f.Machine != "" {
		q, args = q+` AND machine = ?`, append(args, f.Machine)
	}
	if f.Adresse != "" {
		q, args = q+` AND adresse = ?`, append(args, f.Adresse)
	}
	types := f.Types
	if f.SansBruit {
		q += ` AND type NOT IN ('` + SSHRate + `', '` + WebAttaque + `', '` + WinRate + `')`
	}
	if len(types) > 0 {
		q += ` AND type IN (?` + strings.Repeat(`, ?`, len(types)-1) + `)`
		for _, x := range types {
			args = append(args, x)
		}
	}
	if f.Max <= 0 {
		f.Max = 500
	}
	rows, err := db.QueryContext(ctx, q+` ORDER BY derniere DESC, type, machine LIMIT ?`, append(args, f.Max)...) // #nosec G202 -- morceaux fixes, valeurs en paramètres
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Evenement
	for rows.Next() {
		var x Evenement
		var p, d int64
		if err := rows.Scan(&x.Type, &x.Machine, &x.Adresse, &x.Compte, &x.Detail, &x.N, &p, &d); err != nil {
			return nil, err
		}
		x.Premier, x.Dernier = time.Unix(p, 0), time.Unix(d, 0)
		out = append(out, x)
	}
	return out, rows.Err()
}
