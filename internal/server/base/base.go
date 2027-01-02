// SPDX-License-Identifier: GPL-3.0-or-later

// Package base : base SQLite de mirador-server (configuration, machines,
// tokens, audit…). Les métriques et les logs ont leurs propres moteurs
// (SPEC.md § 16.1).
//
// Choix (SPEC.md § 7.2) : modernc.org/sqlite (pur Go, pas de cgo), mode WAL,
// écritures groupées en transactions, une seule connexion d'écriture.
//
// Migrations : fichiers SQL numérotés, embarqués dans le binaire, appliqués
// au démarrage dans une transaction chacun. Avant toute migration d'une base
// existante, une copie cohérente est faite (VACUUM INTO) : revenir en arrière
// = reprendre cette copie (SPEC.md, « Compatibilité et évolution »).
package base

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite" // pilote SQLite pur Go
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed migrations/*.sql
var fichiersMigrations embed.FS

// Ouvrir ouvre (ou crée) la base avec les réglages de sécurité et de
// performance : WAL, clés étrangères, attente en cas de verrou.
//
// Disque plein : SQLite ne peut plus créer son petit fichier partagé
// (« -shm ») et refuse même de lire. La base est alors ouverte en mode
// exclusif, qui s'en passe (voir Exclusive) : le serveur démarre et les
// alertes partent, seules les écritures sont refusées (SPEC § 625).
func Ouvrir(chemin string) (*sql.DB, error) {
	db, err := ouvrir(chemin, "_pragma=journal_mode(WAL)")
	var e *sqlite.Error
	if errors.As(err, &e) && (e.Code()&0xff == sqlite3.SQLITE_IOERR || e.Code()&0xff == sqlite3.SQLITE_FULL) {
		if autre, err2 := ouvrir(chemin, journalExclusif); err2 == nil {
			return autre, nil
		}
	}
	return db, err
}

// Exclusive : base ouverte faute de place en mode exclusif : les commandes
// « mirador-server … » ne peuvent pas la lire en même temps.
func Exclusive(ctx context.Context, db *sql.DB) bool {
	var mode string
	return db.QueryRowContext(ctx, `PRAGMA locking_mode`).Scan(&mode) == nil && strings.EqualFold(mode, "exclusive")
}

// journalExclusif : voir ouvrir.
const journalExclusif = "_pragma=locking_mode(EXCLUSIVE)&_journal_mode=WAL"

// ouvrir : journal est le mode du journal. Le pilote range les _pragma par
// ordre alphabétique ; « _journal_mode » vient après eux tous, donc après
// locking_mode, comme il le faut en mode exclusif.
func ouvrir(chemin, journal string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(chemin), 0o750); err != nil {
		return nil, err
	}
	// temp_store(2) : tables temporaires en mémoire. L'image Docker est en
	// lecture seule et sans /tmp : SQLite ne doit jamais y écrire (VACUUM
	// INTO des sauvegardes, tris). La base est petite : coût négligeable.
	// Une exception : Compacter.
	dsn := "file:" + chemin + "?" + journal + "&_pragma=foreign_keys(1)" +
		"&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=temp_store(2)&_pragma=journal_size_limit(" + strconv.Itoa(limiteWAL) + ")&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite n'écrit qu'une transaction à la fois : une connexion suffit et
	// évite les conflits de verrou.
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err := os.Chmod(chemin, 0o600); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// migration : un fichier NNNN_nom.sql.
type migration struct {
	version int
	nom     string
	sql     string
}

func lireMigrations() ([]migration, error) {
	entrees, err := fs.ReadDir(fichiersMigrations, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entrees {
		num, _, ok := strings.Cut(e.Name(), "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil || v <= 0 {
			return nil, fmt.Errorf("nom de migration invalide %q (NNNN_nom.sql)", e.Name())
		}
		contenu, err := fichiersMigrations.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, nom: e.Name(), sql: string(contenu)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("migrations non consécutives : %s", m.nom)
		}
	}
	return out, nil
}

// VersionAttendue : version du schéma de ce binaire (nombre de migrations).
func VersionAttendue() int {
	migs, err := lireMigrations()
	if err != nil {
		return -1
	}
	return len(migs)
}

// Version renvoie la version du schéma (0 = base vide).
func Version(ctx context.Context, db *sql.DB) (int, error) {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER PRIMARY KEY, nom TEXT NOT NULL, appliquee_le INTEGER NOT NULL)`); err != nil {
		return 0, err
	}
	var v sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT max(version) FROM schema_version`).Scan(&v)
	return int(v.Int64), err
}

// Migrer applique les migrations manquantes. Si la base contient déjà des
// données, une copie est faite avant dans dossierSauvegardes. Renvoie le
// chemin de la copie (vide si aucune n'a été nécessaire).
func Migrer(ctx context.Context, db *sql.DB, dossierSauvegardes string) (string, error) {
	return migrerJusqua(ctx, db, dossierSauvegardes, 0)
}

// migrerJusqua : Migrer, en s'arrêtant à la version cible (0 = dernière).
// La cible sert aux tests (fabriquer une vraie base ancienne).
func migrerJusqua(ctx context.Context, db *sql.DB, dossierSauvegardes string, cible int) (string, error) {
	migs, err := lireMigrations()
	if err != nil {
		return "", err
	}
	if cible > 0 && cible < len(migs) {
		migs = migs[:cible]
	}
	actuelle, err := Version(ctx, db)
	if err != nil {
		return "", err
	}
	if actuelle > len(migs) {
		return "", fmt.Errorf("base en version %d, plus récente que ce binaire (%d) : mettez le serveur à jour", actuelle, len(migs))
	}
	if actuelle == len(migs) {
		return "", nil
	}
	copie := ""
	if actuelle > 0 {
		retirerCopiesCoupees(dossierSauvegardes)
		t := time.Now().UTC()
		if copie = copieRecente(dossierSauvegardes, actuelle, t); copie == "" {
			if copie, err = Copier(ctx, db, dossierSauvegardes,
				fmt.Sprintf("avant-migration-v%d-%s.db", actuelle, t.Format("20060102-150405"))); err != nil {
				return "", fmt.Errorf("copie avant migration impossible, migration annulée : %w", err)
			}
		}
	}
	for _, m := range migs[actuelle:] {
		if err := appliquer(ctx, db, m); err != nil {
			return copie, fmt.Errorf("migration %s : %w (copie de la base avant migration : %s)", m.nom, err, copie)
		}
	}
	// Migration réussie : seules les 3 copies les plus récentes sont
	// gardées (revue du 29/11, S5 : elles s'accumulaient à chaque mise à
	// jour). Une erreur ici ne fait pas échouer le démarrage.
	_ = PurgerCopiesMigration(dossierSauvegardes, CopiesMigrationGardees)
	return copie, nil
}

// CopiesMigrationGardees : copies « avant-migration-*.db » gardées.
const CopiesMigrationGardees = 3

// reCopieMigration : nom des copies d'avant migration (seuls fichiers que
// PurgerCopiesMigration peut supprimer).
var reCopieMigration = regexp.MustCompile(`^avant-migration-v\d+-(\d{8}-\d{6})\.db$`)

// copieRecente : copie entière de la même version, faite depuis moins de dix
// minutes par un démarrage coupé ensuite. Elle sert encore : un serveur tué
// pendant sa migration en refaisait une à chaque relance, et ne démarrait pas
// si c'était dans la même seconde (SPEC § 625).
func copieRecente(dossier string, version int, t time.Time) string {
	l, _ := filepath.Glob(filepath.Join(dossier, fmt.Sprintf("avant-migration-v%d-*.db", version)))
	for _, c := range l {
		m := reCopieMigration.FindStringSubmatch(filepath.Base(c))
		if m == nil {
			continue
		}
		if d, err := time.Parse("20060102-150405", m[1]); err == nil && !d.After(t) && t.Sub(d) < 10*time.Minute {
			return c
		}
	}
	return ""
}

// retirerCopiesCoupees : copies arrêtées en route (arrêt brutal). Une copie à
// côté de son journal n'a pas été finie ; avant le § 625, elle portait le nom
// d'une bonne.
func retirerCopiesCoupees(dossier string) {
	for _, fin := range []string{".db-journal", ".db" + suffixeCopie, ".db" + suffixeCopie + "-journal"} {
		l, _ := filepath.Glob(filepath.Join(dossier, "avant-migration-v*"+fin))
		for _, f := range l {
			if fin == ".db-journal" {
				_ = os.Remove(strings.TrimSuffix(f, "-journal"))
			}
			_ = os.Remove(f)
		}
	}
}

// PurgerCopiesMigration ne garde que les « garder » copies d'avant
// migration les plus récentes (date dans le nom) du dossier. Aucun autre
// fichier n'est touché.
func PurgerCopiesMigration(dossier string, garder int) error {
	entrees, err := os.ReadDir(dossier)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type copieDatee struct{ nom, date string }
	var copies []copieDatee
	for _, e := range entrees {
		if m := reCopieMigration.FindStringSubmatch(e.Name()); m != nil && e.Type().IsRegular() {
			copies = append(copies, copieDatee{e.Name(), m[1]})
		}
	}
	// Plus récente d'abord (date du nom ; à date égale, l'ordre du nom).
	sort.Slice(copies, func(i, j int) bool {
		if copies[i].date != copies[j].date {
			return copies[i].date > copies[j].date
		}
		return copies[i].nom > copies[j].nom
	})
	var errs []error
	for _, c := range copies[min(max(garder, 1), len(copies)):] {
		errs = append(errs, os.Remove(filepath.Join(dossier, c.nom)))
	}
	return errors.Join(errs...)
}

// appliquer exécute une migration et note sa version, dans une transaction :
// en cas d'erreur, rien n'est modifié.
func appliquer(ctx context.Context, db *sql.DB, m migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version(version, nom, appliquee_le) VALUES (?, ?, ?)`,
		m.version, m.nom, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// DisquePlein : la base refuse d'écrire faute de place.
func DisquePlein(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_FULL
}

// margeCopie : place laissée libre après une copie de la base.
const margeCopie = 16 << 20

// assezDePlace : la copie (données seules, sans les pages vides) doit tenir
// sur le disque. Place ou taille illisible : on essaie quand même.
func assezDePlace(ctx context.Context, db *sql.DB, dossier string) error {
	var pages, vides, taille uint64
	if db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages) != nil ||
		db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&vides) != nil ||
		db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&taille) != nil || vides > pages {
		return nil
	}
	libre, err := placeLibre(dossier)
	besoin := (pages-vides)*taille + margeCopie
	if err != nil || libre >= besoin {
		return nil
	}
	return fmt.Errorf("pas assez de place pour copier la base : %d Mo libres, %d Mo nécessaires (dossier %s)", libre>>20, besoin>>20+1, dossier)
}

// Copier fait une copie cohérente de la base pendant qu'elle tourne
// (VACUUM INTO : compacte et ne bloque pas les lecteurs). Sert aux migrations
// et aux sauvegardes.
func Copier(ctx context.Context, db *sql.DB, dossier, nom string) (string, error) {
	if strings.ContainsAny(nom, `/\'`) {
		return "", errors.New("nom de copie invalide")
	}
	if err := os.MkdirAll(dossier, 0o700); err != nil {
		return "", err
	}
	if err := assezDePlace(ctx, db, dossier); err != nil {
		return "", err
	}
	chemin := filepath.Join(dossier, nom)
	if _, err := os.Stat(chemin); err == nil {
		return "", fmt.Errorf("%s existe déjà", chemin)
	}
	// Écrite à côté, puis renommée : un arrêt brutal ne laisse jamais une moitié
	// de copie sous le nom d'une bonne (SPEC § 625).
	tmp := chemin + suffixeCopie
	retirer := func() {
		for _, x := range []string{"", "-journal", "-wal", "-shm"} {
			_ = os.Remove(tmp + x)
		}
	}
	retirer() // reste d'une copie coupée
	// VACUUM INTO n'accepte pas de paramètre lié : apostrophes doublées
	// (un dossier de données « l'équipe » cassait les sauvegardes).
	_, err := db.ExecContext(ctx, `VACUUM INTO '`+strings.ReplaceAll(tmp, "'", "''")+`'`) // #nosec G202 -- chemin contrôlé, apostrophes échappées
	if err == nil {
		err = os.Chmod(tmp, 0o600)
	}
	if err == nil {
		err = synchroniser(tmp)
	}
	if err == nil {
		err = os.Rename(tmp, chemin)
	}
	if err != nil {
		// Copie ratée (place manquante) : retirée. Avant, elle restait et
		// finissait de remplir le disque, un fichier de plus par relance.
		retirer()
		return "", err
	}
	return chemin, nil
}

// suffixeCopie : copie en cours d'écriture.
const suffixeCopie = ".tmp"

// synchroniser : contenu sur le disque avant le renommage.
func synchroniser(chemin string) error {
	f, err := os.OpenFile(chemin, os.O_RDWR, 0) // #nosec G304 -- fichier que ce paquet vient d'écrire
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// Controler vérifie une copie de base sans la modifier (relecture d'une
// sauvegarde, SPEC § 520).
func Controler(ctx context.Context, chemin string) error {
	db, err := sql.Open("sqlite", "file:"+chemin+"?mode=ro&immutable=1&_pragma=temp_store(2)")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&res); err != nil {
		return fmt.Errorf("base illisible : %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("base abîmée : %s", res)
	}
	return nil
}
