// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// Connexion unique OIDC (SPEC § 177) : liens entre comptes et identités.

var (
	// ErrIdentiteRetiree : identité retirée d'un compte repris en main.
	ErrIdentiteRetiree = errors.New("cette identité a été retirée d'un compte repris en main : se connecter par mot de passe, puis la lier depuis « Mon compte »")
	// ErrCompteChange : compte repris en main, désactivé ou modifié ailleurs
	// depuis l'ouverture de la session.
	ErrCompteChange = errors.New("ce compte vient d'être modifié ailleurs : se reconnecter")
)

// ErrAutreIdentite : le compte est déjà lié à une autre identité.
var ErrAutreIdentite = errors.New("ce compte est lié à une autre identité du fournisseur")

// LierOIDC lie le compte à l'identité (première connexion unique, par le
// nom). Déjà lié à la même : rien à faire ; à une autre : refusé (jamais
// remplacée ici). Identité retirée d'un compte repris en main : refusée.
func LierOIDC(ctx context.Context, db *sql.DB, nom, sujet, adresse string, t time.Time) error {
	u, err := LireUtilisateur(ctx, db, nom)
	if err != nil {
		return err
	}
	switch u.SujetOIDC {
	case sujet:
		return nil
	case "":
	default:
		return ErrAutreIdentite
	}
	if retiree, err := IdentiteRetiree(ctx, db, sujet); err != nil {
		return err
	} else if retiree {
		return ErrIdentiteRetiree
	}
	return modifier(ctx, db, nom, "utilisateur_oidc_lie", "", sujet, "oidc:"+nom, adresse, t, false,
		`UPDATE utilisateurs SET oidc_sujet = ? WHERE oidc_sujet = '' AND nom = ?`, sujet)
}

// IdentiteRetiree : identité retirée d'un compte repris en main (SPEC § 310).
func IdentiteRetiree(ctx context.Context, db *sql.DB, sujet string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM oidc_retirees WHERE sujet = ?`, sujet).Scan(&n)
	return n > 0, err
}

// LierOIDCSession : la personne lie elle-même son compte (« Mon compte »,
// après un code 2FA). u : compte tel que sa session le connaît ; refusé s'il a
// changé depuis (mot de passe, 2FA, désactivé). Une identité retirée peut
// revenir par ce chemin : la personne a prouvé qu'elle tient le compte.
func LierOIDCSession(ctx context.Context, db *sql.DB, u Utilisateur, sujet, adresse string, t time.Time) error {
	frais, err := LireUtilisateurID(ctx, db, u.ID)
	if err != nil {
		return err
	}
	if frais.Desactive || frais.Generation != u.Generation {
		return ErrCompteChange
	}
	switch frais.SujetOIDC {
	case sujet:
		return nil
	case "":
	default:
		return ErrAutreIdentite
	}
	err = modifier(ctx, db, u.Nom, "utilisateur_oidc_lie", "", sujet, "oidc:"+u.Nom, adresse, t, false,
		`UPDATE utilisateurs SET oidc_sujet = ? WHERE oidc_sujet = '' AND desactive = 0 AND generation = ? AND nom = ?`, sujet, u.Generation)
	if errors.Is(err, ErrUtilisateurInconnu) {
		return ErrCompteChange
	}
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM oidc_retirees WHERE sujet = ?`, sujet)
	return err
}

// RetirerIdentite : compte repris en main (« utilisateur-secours », 2FA
// effacée par un administrateur). Retire le lien, ferme les sessions, et
// retient l'identité pour qu'elle ne revienne pas toute seule. Vrai : il y
// avait un lien. À appeler après le nouveau mot de passe (sessions d'avant
// fermées) et avant d'effacer la 2FA.
func RetirerIdentite(ctx context.Context, db *sql.DB, nom, qui, adresse string, t time.Time) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	res, err := tx.ExecContext(ctx, `INSERT INTO oidc_retirees(sujet, compte, le)
		SELECT oidc_sujet, nom, ? FROM utilisateurs WHERE nom = ? AND oidc_sujet != ''
		ON CONFLICT(sujet) DO UPDATE SET compte = excluded.compte, le = excluded.le`, t.Unix(), nom)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	var sujet string
	if err := tx.QueryRowContext(ctx, `SELECT oidc_sujet FROM utilisateurs WHERE nom = ?`, nom).Scan(&sujet); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE utilisateurs SET oidc_sujet = '', generation = generation + 1 WHERE nom = ?`, nom); err != nil {
		return false, err
	}
	if err := auditer(ctx, tx, qui, "utilisateur_oidc_delie", nom, sujet, "", adresse, t); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// DelierOIDC retire le lien (page Utilisateurs) : la prochaine connexion
// unique liera de nouveau le compte.
func DelierOIDC(ctx context.Context, db *sql.DB, nom, qui, adresse string, t time.Time) error {
	u, err := LireUtilisateur(ctx, db, nom)
	if err != nil {
		return err
	}
	if u.SujetOIDC == "" {
		return nil
	}
	return modifier(ctx, db, nom, "utilisateur_oidc_delie", u.SujetOIDC, "", qui, adresse, t, false,
		`UPDATE utilisateurs SET oidc_sujet = '' WHERE nom = ?`)
}

// UtilisateurOIDC : compte lié à cette identité (ErrUtilisateurInconnu sinon).
func UtilisateurOIDC(ctx context.Context, db *sql.DB, sujet string) (Utilisateur, error) {
	if sujet == "" {
		return Utilisateur{}, ErrUtilisateurInconnu
	}
	u, err := scannerUtilisateur(db.QueryRowContext(ctx, `SELECT `+colonnesUtilisateur+` FROM utilisateurs WHERE oidc_sujet = ?`, sujet))
	if errors.Is(err, sql.ErrNoRows) {
		return Utilisateur{}, ErrUtilisateurInconnu
	}
	return u, err
}

// CreerUtilisateurOIDC crée un compte à la première connexion unique, lié
// à l'identité, avec un mot de passe aléatoire jamais montré (la personne se
// connecte par le fournisseur ; un admin peut lui en donner un).
func CreerUtilisateurOIDC(ctx context.Context, db *sql.DB, nom, role, sujet, adresse string, t time.Time) error {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	mdp := base64.RawURLEncoding.EncodeToString(b)
	if err := CreerUtilisateur(ctx, db, nom, role, mdp, "oidc:"+nom, adresse, t); err != nil {
		return err
	}
	if err := LierOIDC(ctx, db, nom, sujet, adresse, t); err != nil {
		// Identité déjà liée à un autre compte (index unique) : compte retiré.
		_, _ = db.ExecContext(ctx, `DELETE FROM utilisateurs WHERE nom = ? AND connecte_le = 0`, nom)
		return err
	}
	return nil
}

// NomDepuisOIDC : nom de compte tiré d'une revendication (« Léa.Martin »,
// « lea@exemple.fr » → « lea.martin », « lea ») ; vide si impossible.
func NomDepuisOIDC(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if i := strings.IndexByte(v, '@'); i > 0 {
		v = v[:i]
	}
	if VerifierNom(v) != nil {
		return ""
	}
	return v
}
