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

// ErrAutreIdentite : le compte est déjà lié à une autre identité.
var ErrAutreIdentite = errors.New("ce compte est lié à une autre identité du fournisseur")

// LierOIDC lie le compte à l'identité (première connexion unique). Déjà lié
// à la même : rien à faire ; à une autre : refusé (jamais remplacée ici).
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
	return modifier(ctx, db, nom, "utilisateur_oidc_lie", "", sujet, "oidc:"+nom, adresse, t, false,
		`UPDATE utilisateurs SET oidc_sujet = ? WHERE nom = ? AND oidc_sujet = ''`, sujet)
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
