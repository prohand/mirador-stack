// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/heuresure"
)

// Plafonds de l'état (revue du 23/12) : une machine compromise envoyait des
// noms de paquets inventés, tous gardés en mémoire et en base. Une clé compte
// pour sa taille plus fraisCle (table, index, mémoire).
//   - partMax : une famille (« pkg| », « ct| », « port| », « fic| », « cho| »…) d'une machine. Une
//     vraie machine en est loin : 200 paquets font ~30 Kio ;
//   - etatMax : tout le parc.
//
// « boot| », « noyau| » et « agent| » : une clé par machine, pas de plafond.
const (
	fraisCle = 100
	partMax  = 512 << 10
	etatMax  = 16 << 20
)

// pageEtat : clés lues à la fois au démarrage (table déjà énorme : elle
// n'est jamais entière en mémoire).
const pageEtat = 1000

// charger : état gardé en base (au premier tour), page par page, ramené sous
// les plafonds après chaque page.
func (d *Detecteur) charger(ctx context.Context, t time.Time) error {
	d.etat = map[string]string{}
	for derniere, n := "", pageEtat; n == pageEtat; {
		var maj map[string]string
		var err error
		if derniere, n, maj, err = d.chargerPage(ctx, derniere, t); err != nil {
			return err
		}
		if err := d.corriger(ctx, maj, d.surplus(nil, nil)); err != nil {
			return err
		}
	}
	d.charge = true
	return nil
}

// chargerPage : les clés qui suivent « apres ». Renvoie la dernière clé lue,
// le nombre de clés, et les dates de paquets à corriger en base. La lecture
// est fermée au retour : la base n'a qu'une connexion.
func (d *Detecteur) chargerPage(ctx context.Context, apres string, t time.Time) (derniere string, n int, maj map[string]string, err error) {
	rows, err := d.DB.QueryContext(ctx, `SELECT cle, valeur FROM changements_etat WHERE cle > ? ORDER BY cle LIMIT ?`, apres, pageEtat)
	if err != nil {
		return "", 0, nil, err
	}
	defer rows.Close()
	maj = map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return "", 0, nil, err
		}
		if strings.HasPrefix(k, "pkg|") {
			if bonne := valeurPaquet(v, t); bonne != v {
				v, maj[k] = bonne, bonne
			}
		}
		d.etat[k] = v
		derniere = k
		n++
	}
	return derniere, n, maj, rows.Err()
}

// corriger : pendant le chargement, dates corrigées et clés en trop effacées.
func (d *Detecteur) corriger(ctx context.Context, maj map[string]string, oublier []string) error {
	if len(maj) == 0 && len(oublier) == 0 {
		return nil
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for k, v := range maj {
		if _, err := tx.ExecContext(ctx, `UPDATE changements_etat SET valeur = ? WHERE cle = ?`, v, k); err != nil {
			return err
		}
	}
	for _, k := range oublier {
		if _, err := tx.ExecContext(ctx, `DELETE FROM changements_etat WHERE cle = ?`, k); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, k := range oublier {
		delete(d.etat, k)
	}
	return nil
}

// part : « pkg|web1 » pour « pkg|web1|curl|8 » ; vide si la clé n'a pas de
// plafond.
func part(cle string) string {
	famille, reste, _ := strings.Cut(cle, "|")
	if !slices.Contains([]string{"pkg", "ct", "port", "fic", "tac", "cho", "sui", "dos"}, famille) {
		return ""
	}
	machine, _, _ := strings.Cut(reste, "|")
	return cle[:len(famille)+1+len(machine)]
}

// surplus : clés à oublier pour tenir partMax et etatMax, les plus anciennes
// d'abord. Une clé lue à ce tour (vues) n'est jamais oubliée : elle serait
// signalée de nouveau au tour suivant ; leur nombre est déjà borné (2 000
// séries par lecture, 3 Mio d'étiquettes par machine).
//
// Parc au-delà d'etatMax : le plafond par part est divisé par deux jusqu'à ce
// que le total passe. Les plus grosses parts sont donc coupées en premier ;
// les petites (les vraies machines) restent entières.
func (d *Detecteur) surplus(maj map[string]string, vues map[string]bool) []string {
	tailles := map[string]int{}
	compter := func(k, v string) {
		if p := part(k); p != "" {
			tailles[p] += len(k) + len(v) + fraisCle
		}
	}
	for k, v := range d.etat {
		if _, change := maj[k]; !change {
			compter(k, v)
		}
	}
	for k, v := range maj {
		compter(k, v)
	}
	plafond := partMax
	for ; plafond > 0; plafond /= 2 {
		total := 0
		for _, n := range tailles {
			total += min(n, plafond) // une part trop grosse va être coupée : comptée au plafond
		}
		if total <= etatMax {
			break
		}
	}
	libres := map[string][]string{} // part trop grosse → clés pas lues à ce tour
	for k := range d.etat {
		if p := part(k); tailles[p] > plafond && !vues[k] {
			libres[p] = append(libres[p], k)
		}
	}
	var out []string
	for p, cles := range libres {
		sort.Slice(cles, func(i, j int) bool {
			a, b := nombre(d.etat[cles[i]]), nombre(d.etat[cles[j]])
			return a < b || a == b && cles[i] < cles[j]
		})
		for _, k := range cles {
			if tailles[p] <= plafond {
				break
			}
			tailles[p] -= len(k) + len(d.etat[k]) + fraisCle
			out = append(out, k)
		}
	}
	return out
}

// nombre : nombre au début d'une valeur, avant « + » (paquet) ou « | »
// (conteneur) ; 0 s'il n'y en a pas. Comme CAST dans SQLite.
func nombre(v string) int64 {
	if i := strings.IndexAny(v, "+|"); i >= 0 {
		v = v[:i]
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

// valeurPaquet : ce qui est gardé pour un paquet, d'après la valeur déjà
// gardée (ou la date reçue, s'il est nouveau). Le ménage lit le nombre du
// début : plus de 4 jours, la clé est oubliée.
//   - date d'installation passée : elle seule, jamais repoussée. La même
//     version réinstallée ensuite est donc signalée ;
//   - date dans le futur (horloge fausse, ou machine compromise : la clé
//     n'était jamais oubliée) : « heure du serveur+date ». L'heure est
//     refaite une fois par jour tant que le paquet est envoyé (et au
//     démarrage du serveur), pour ne pas le signaler encore et encore. Une
//     fois la date passée, elle seule est gardée ;
//   - valeur illisible : l'heure du serveur.
func valeurPaquet(v string, t time.Time) string {
	maintenant := strconv.FormatInt(t.Unix(), 10)
	le, err := strconv.ParseInt(v[strings.Index(v, "+")+1:], 10, 64)
	switch vu := nombre(v); {
	case err != nil:
		return maintenant
	case le <= t.Unix():
		return strconv.FormatInt(le, 10)
	case vu > t.Unix() || vu < t.Add(-24*time.Hour).Unix():
		return maintenant + "+" + strconv.FormatInt(le, 10)
	}
	return v
}

// fenetreFusion : des paquets installés à moins de 30 min d'un changement
// « paquets » de la même machine y sont ajoutés (une mise à jour = une ligne).
const fenetreFusion = 30 * time.Minute

// tailleMaxDetail : au-delà, la liste des paquets est coupée.
const tailleMaxDetail = 4000

// ecrire : état et changements en une transaction ; ménage de temps en temps.
// oublier : clés retirées tout de suite (ports fermés : sinon « fermé »
// serait redit à chaque tour ; clés au-delà des plafonds : voir surplus).
func (d *Detecteur) ecrire(ctx context.Context, maj map[string]string, evs []nouveau, disparus, oublier []string, t time.Time) error {
	purger := t.Sub(d.purgeeLe) >= 6*time.Hour
	if len(maj) == 0 && len(evs) == 0 && len(oublier) == 0 && !purger {
		return nil
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for k, v := range maj {
		if _, err := tx.ExecContext(ctx, `INSERT INTO changements_etat(cle, valeur) VALUES (?, ?)
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, k, v); err != nil {
			return err
		}
	}
	ajoutees := map[string]bool{} // machines avec une nouvelle ligne
	for _, e := range evs {
		if e.fusion {
			var id int64
			var detail string
			err := tx.QueryRowContext(ctx, `SELECT id, detail FROM changements WHERE machine = ? AND type = ? AND le >= ?
				ORDER BY le DESC LIMIT 1`, e.Machine, e.Type, e.Le.Add(-fenetreFusion).Unix()).Scan(&id, &detail)
			if err == nil {
				if _, err := tx.ExecContext(ctx, `UPDATE changements SET detail = ? WHERE id = ?`, couper(detail+", "+e.Detail), id); err != nil {
					return err
				}
				continue
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO changements(machine, le, type, detail) VALUES (?, ?, ?, ?)`,
			e.Machine, e.Le.Unix(), e.Type, couper(e.Detail)); err != nil {
			return err
		}
		ajoutees[e.Machine] = true
	}
	// Plafond par machine (SPEC § 181 (revue du 10/12)) : au-delà de
	// parMachine lignes, les plus anciennes (par ordre d'écriture, pas par
	// date : la date vient des métriques de la machine) sont effacées.
	// Seulement pour les machines qui ont eu une ligne à ce tour.
	for m := range ajoutees {
		if _, err := tx.ExecContext(ctx, `DELETE FROM changements WHERE machine = ? AND id IN
			(SELECT id FROM changements WHERE machine = ? ORDER BY id DESC LIMIT -1 OFFSET ?)`, m, m, parMachine); err != nil {
			return err
		}
	}
	for _, k := range oublier {
		if _, err := tx.ExecContext(ctx, `DELETE FROM changements_etat WHERE cle = ?`, k); err != nil {
			return err
		}
	}
	if purger {
		if _, err := tx.ExecContext(ctx, `DELETE FROM changements WHERE le < ?`, heuresure.PourPurger(t).Add(-Conservation).Unix()); err != nil {
			return err
		}
		// Conteneurs disparus (voir conteneursDisparus).
		for _, k := range disparus {
			if _, err := tx.ExecContext(ctx, `DELETE FROM changements_etat WHERE cle = ?`, k); err != nil {
				return err
			}
		}
		// Paquets : l'agent ne les envoie que 48 h ; état gardé 4 jours
		// (voir valeurPaquet ; CAST lit le nombre avant « + »).
		if _, err := tx.ExecContext(ctx, `DELETE FROM changements_etat WHERE cle LIKE 'pkg|%' AND CAST(valeur AS INTEGER) < ?`,
			heuresure.PourPurger(t).Add(-96*time.Hour).Unix()); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for k, v := range maj {
		d.etat[k] = v
	}
	for _, k := range oublier {
		delete(d.etat, k)
	}
	if purger {
		d.purgeeLe = t
		for _, k := range disparus {
			delete(d.etat, k)
		}
		for k, v := range d.etat {
			if strings.HasPrefix(k, "pkg|") && nombre(v) < t.Add(-96*time.Hour).Unix() {
				delete(d.etat, k)
			}
		}
	}
	return nil
}

func couper(s string) string {
	if len(s) <= tailleMaxDetail {
		return s
	}
	i := strings.LastIndex(s[:tailleMaxDetail], ", ")
	if i < 0 {
		i = tailleMaxDetail
	}
	return s[:i] + "…"
}

// Lister : changements d'une machine depuis une date, les plus récents
// d'abord (max lignes).
func Lister(ctx context.Context, db *sql.DB, machine string, depuis time.Time, max int) ([]Changement, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, machine, le, type, detail FROM changements WHERE machine = ? AND le >= ?
		ORDER BY le DESC, id DESC LIMIT ?`, machine, depuis.Unix(), max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Changement
	for rows.Next() {
		var c Changement
		var le int64
		if err := rows.Scan(&c.ID, &c.Machine, &le, &c.Type, &c.Detail); err != nil {
			return nil, err
		}
		c.Le = time.Unix(le, 0)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Entre : changements d'une machine entre deux dates (bornes comprises),
// les plus récents d'abord (max lignes). Page d'une alerte (SPEC § 189).
func Entre(ctx context.Context, db *sql.DB, machine string, debut, fin time.Time, max int) ([]Changement, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, machine, le, type, detail FROM changements WHERE machine = ? AND le >= ? AND le <= ?
		ORDER BY le DESC, id DESC LIMIT ?`, machine, debut.Unix(), fin.Unix(), max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Changement
	for rows.Next() {
		var c Changement
		var le int64
		if err := rows.Scan(&c.ID, &c.Machine, &le, &c.Type, &c.Detail); err != nil {
			return nil, err
		}
		c.Le = time.Unix(le, 0)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListerType : changements d'un type, toutes machines, depuis une date, les
// plus récents d'abord (max lignes). Une requête pour tout le parc (page
// Conteneurs, SPEC § 141 : avant, une requête par machine).
func ListerType(ctx context.Context, db *sql.DB, typ string, depuis time.Time, max int) ([]Changement, error) {
	return lister(ctx, db, Choix{Type: typ, Depuis: depuis, Max: max})
}

// Choix : filtre d'une liste de changements d'un type.
type Choix struct {
	Type        string
	Machine     string // vide : toutes
	DebutDetail string // vide : tous
	Depuis      time.Time
	Max         int
	// sansReconnus : sans ceux que « C'est moi » a fermés (SPEC § 606).
	sansReconnus bool
}

const ouChoix = ` FROM changements WHERE type = ?1 AND le >= ?2 AND (?3 = '' OR machine = ?3) AND substr(detail, 1, length(?4)) = ?4
	AND (?5 = 0 OR reconnu = '')`

func (f Choix) valeurs() []any {
	return []any{f.Type, f.Depuis.Unix(), f.Machine, f.DebutDetail, f.sansReconnus}
}

// ListerChoix : les plus récents d'abord (Max lignes), et combien il y en a
// en tout. Le compte n'est demandé que si la liste est pleine.
func ListerChoix(ctx context.Context, db *sql.DB, f Choix) ([]Changement, int, error) {
	l, err := lister(ctx, db, f)
	if err != nil || len(l) < f.Max {
		return l, len(l), err
	}
	n := len(l)
	err = db.QueryRowContext(ctx, `SELECT count(*)`+ouChoix, f.valeurs()...).Scan(&n)
	return l, n, err
}

func lister(ctx context.Context, db *sql.DB, f Choix) ([]Changement, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, machine, le, type, detail`+ouChoix+`
		ORDER BY le DESC, id DESC LIMIT ?6`, append(f.valeurs(), f.Max)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Changement
	for rows.Next() {
		var c Changement
		var le int64
		if err := rows.Scan(&c.ID, &c.Machine, &le, &c.Type, &c.Detail); err != nil {
			return nil, err
		}
		c.Le = time.Unix(le, 0)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Avant : dernier changement d'une machine dans la fenêtre qui précède t
// (message d'alerte : « 12 min avant : … »).
func Avant(ctx context.Context, db *sql.DB, machine string, t time.Time, fenetre time.Duration) (Changement, bool) {
	var c Changement
	var le int64
	err := db.QueryRowContext(ctx, `SELECT id, machine, le, type, detail FROM changements WHERE machine = ? AND le <= ? AND le >= ?
		ORDER BY le DESC, id DESC LIMIT 1`, machine, t.Unix(), t.Add(-fenetre).Unix()).Scan(&c.ID, &c.Machine, &le, &c.Type, &c.Detail)
	if err != nil {
		return Changement{}, false
	}
	c.Le = time.Unix(le, 0)
	return c, true
}

// Titre : « Paquets », « Redémarrage »… (affichage).
func Titre(typ string) string {
	switch typ {
	case Paquets:
		return "Paquets"
	case Redemarrage:
		return "Redémarrage"
	case Noyau:
		return "Noyau"
	case Agent:
		return "Agent"
	case Conteneur:
		return "Conteneur"
	case Port:
		return "Port"
	case Compte:
		return "Compte"
	case Droits:
		return "Droits"
	case Fichier:
		return "Fichier sensible"
	case Tache:
		return "Tâche ou service"
	case Suid:
		return "Droits root"
	}
	return typ
}

// Resume : texte court (message, repère sur les courbes).
func (c Changement) Resume() string {
	switch c.Type {
	case Paquets:
		n := strings.Count(c.Detail, ", ") + 1
		if strings.HasSuffix(c.Detail, "…") {
			return "Paquets mis à jour (plus de " + strconv.Itoa(n) + ")"
		}
		if n == 1 {
			return "1 paquet mis à jour : " + c.Detail
		}
		return strconv.Itoa(n) + " paquets mis à jour"
	case Agent:
		return c.Detail
	}
	return c.Detail
}
