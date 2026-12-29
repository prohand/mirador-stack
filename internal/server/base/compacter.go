// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Rendre la place vide (SPEC § 518) : SQLite garde pour lui la place des
// lignes effacées, le fichier ne rétrécit jamais seul.

const (
	placeVideMin   = 16 << 20  // moins : rien à y gagner
	margePlace     = 512 << 20 // laissée libre pendant la compaction
	dureeMaxCompte = 2 * time.Minute
	// limiteWAL : taille gardée par le journal (-wal) une fois vidé. Sans
	// limite, il garde pour toujours celle de sa plus grosse écriture.
	limiteWAL = 16 << 20
)

// placeLibre : octets libres du disque (remplaçable dans les tests).
var placeLibre = func(dossier string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dossier, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil // #nosec G115 -- taille de bloc positive
}

// DossierTemporaire : où SQLite écrit sa copie de travail. L'image Docker n'a
// pas de /tmp ; à appeler avant d'ouvrir une base.
func DossierTemporaire(dossier string) error { return os.Setenv("SQLITE_TMPDIR", dossier) }

// Compacter réécrit la base si un quart au moins est vide. Renvoie les octets
// rendus au disque ; 0 : rien à faire. La base répond de nouveau à la fin ; en
// cas d'arrêt ou d'erreur, elle reste telle qu'avant.
func Compacter(ctx context.Context, db *sql.DB, chemin string) (rendu int64, err error) {
	ctx, fin := context.WithTimeout(ctx, dureeMaxCompte)
	defer fin()
	c, err := db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	var pages, vides, taille int64
	if err := c.QueryRowContext(ctx, `SELECT (SELECT page_count FROM pragma_page_count), (SELECT freelist_count FROM pragma_freelist_count),
		(SELECT page_size FROM pragma_page_size)`).Scan(&pages, &vides, &taille); err != nil {
		return 0, err
	}
	if vides*taille < placeVideMin || vides*4 < pages {
		return 0, nil
	}
	// Écrit deux fois avant de rétrécir : copie de travail, puis journal.
	libre, err := placeLibre(filepath.Dir(chemin))
	if err != nil {
		return 0, err
	}
	if besoin := uint64(pages-vides)*uint64(taille)*2 + margePlace; libre < besoin { // #nosec G115 -- compte de pages positif
		return 0, fmt.Errorf("pas assez de place libre : %d Mo, il en faut %d", libre>>20, besoin>>20)
	}
	// Copie de travail sur le disque : en mémoire (réglage habituel), elle
	// prendrait autant de RAM que la base.
	if _, err := c.ExecContext(ctx, `PRAGMA temp_store = 1`); err != nil {
		return 0, err
	}
	defer func() {
		_, e := c.ExecContext(context.WithoutCancel(ctx), `PRAGMA temp_store = 2`)
		err = errors.Join(err, e)
	}()
	if _, err := c.ExecContext(ctx, `VACUUM`); err != nil {
		return 0, err
	}
	if _, err := c.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return 0, err
	}
	var apres int64
	err = c.QueryRowContext(ctx, `SELECT page_count FROM pragma_page_count`).Scan(&apres)
	return (pages - apres) * taille, err
}
