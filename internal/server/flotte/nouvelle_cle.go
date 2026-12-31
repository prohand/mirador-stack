// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/signature"
)

// Document « nouvelle clé » (SPEC § 579), fait par « mirador-release
// annoncer-cle » et collé dans l'interface. Le serveur le garde et le joint aux
// versions signées par cette clé ; chaque machine le vérifie elle-même.

const cleNouvelleCle = "maj.nouvelle_cle"

// formatCleDouble : ce qu'une machine peut annoncer (EnteteCleDouble), montré
// dans l'interface.
var formatCleDouble = regexp.MustCompile(`^(aucune|manuelle|[0-9a-f]{16}(,[0-9a-f]{16}){0,3})$`)

// LireNouvelleCle : document gardé (nil s'il n'y en a pas). Revérifié à chaque
// lecture : il ne vaut plus rien si les clés actuelles ont changé depuis.
func LireNouvelleCle(ctx context.Context, db *sql.DB) (*signature.Annonce, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleNouvelleCle).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || err == nil && v == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return verifierNouvelleCle(ctx, db, v)
}

func verifierNouvelleCle(ctx context.Context, db *sql.DB, brut string) (*signature.Annonce, error) {
	a, err := signature.LireAnnonce([]byte(strings.TrimSpace(brut)))
	if err != nil {
		return nil, err
	}
	cles, err := clesVerification(ctx, db)
	if err != nil {
		return nil, err
	}
	if err := majagent.VerifierAnnonce(a, cles); err != nil {
		return nil, err
	}
	return a, nil
}

// DefinirNouvelleCle : garde un document, ou l'oublie (vide). Les machines qui
// ont déjà pris la clé la gardent.
func DefinirNouvelleCle(ctx context.Context, db *sql.DB, brut, qui string, maintenant time.Time) error {
	avant := ""
	if a, _ := LireNouvelleCle(ctx, db); a != nil {
		avant = majagent.EmpreinteCle(a.Cle)
	}
	valeur, apres := "", ""
	if strings.TrimSpace(brut) != "" {
		a, err := verifierNouvelleCle(ctx, db, brut)
		if err != nil {
			return err
		}
		b, err := json.Marshal(a)
		if err != nil {
			return err
		}
		valeur, apres = string(b), majagent.EmpreinteCle(a.Cle)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleNouvelleCle, valeur, maintenant.Unix(), qui); err != nil {
		return err
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "nouvelle_cle", "", avant, apres, ""); err != nil {
		return err
	}
	return tx.Commit()
}
