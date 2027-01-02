// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"

	"mirador-stack/internal/i18n"
)

// Rôles (brief : lecture seule et admin).
const (
	RoleAdmin   = "admin"
	RoleLecture = "lecture"
)

// Utilisateur : un compte de l'interface.
type Utilisateur struct {
	ID          int64
	Nom, Role   string
	MotDePasse  string // empreinte Argon2id
	TOTP        string // secret chiffré ; '' = 2FA pas encore créée
	TOTPDernier int64
	Generation  int64
	Desactive   bool
	CreeLe      int64
	ConnecteLe  int64
	Theme       string // clair, sombre, auto ; '' = réglage du serveur
	SansAides   bool   // aides de l'interface masquées (choix de l'utilisateur)
	Formes      bool   // un signe (✓ ▲ ✕) en plus des couleurs (daltonisme, SPEC § 248.6)
	Apparence   string // apparence de l'interface : '' classique, ardoise, sobre, editorial, boreal, terminal, prune (SPEC § 253, 290)
	Menu        string // menu réorganisé (JSON, SPEC § 79) ; '' = par défaut
	Langue      string // « fr », « en » ; '' = langue du navigateur (SPEC § 159)
	Perimetre   string // compte lecture limité : « site:a,b », « groupe:x » ; '' = tout (SPEC § 176)
	SujetOIDC   string // identité de connexion unique liée (« émetteur|sujet », SPEC § 177) ; '' = aucune
	// Vues retenues par le compte (SPEC § 182) : période des fiches machine
	// et des tableaux, onglet de la vue d'ensemble, vue des conteneurs ;
	// '' = défaut de la page.
	Periode, VueAccueil, VueConteneurs, VueAlertes string
}

// Erreurs.
var (
	ErrUtilisateurInconnu = errors.New("utilisateur inconnu")
	ErrDernierAdmin       = errors.New("il doit rester au moins un administrateur actif")
)

var reNomUtilisateur = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// VerifierNom : 2 à 32 caractères, minuscules, chiffres, « . _ - ».
func VerifierNom(nom string) error {
	if !reNomUtilisateur.MatchString(nom) {
		return errors.New("nom : 2 à 32 caractères (minuscules, chiffres, . _ -)")
	}
	return nil
}

func verifierRole(r string) error {
	if r != RoleAdmin && r != RoleLecture {
		return fmt.Errorf("rôle %q : admin ou lecture", r)
	}
	return nil
}

type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

// auditer écrit une ligne dans le journal d'audit (jamais de secret). Même
// table et mêmes colonnes que console.Auditer : à changer ensemble.
func auditer(ctx context.Context, x execer, qui, action, objet, avant, apres, adresse string, t time.Time) error {
	_, err := x.ExecContext(ctx, `INSERT INTO audit(le, qui, action, objet, avant, apres, adresse) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.Unix(), qui, action, objet, avant, apres, adresse)
	return err
}

const colonnesUtilisateur = `id, nom, role, mot_de_passe, totp, totp_dernier, generation, desactive, cree_le, connecte_le, theme, sans_aides, menu, langue, perimetre, oidc_sujet, periode, vue_accueil, vue_conteneurs, vue_alertes, formes, apparence`

func scannerUtilisateur(sc interface{ Scan(...any) error }) (Utilisateur, error) {
	var u Utilisateur
	var d, sa, fo int
	err := sc.Scan(&u.ID, &u.Nom, &u.Role, &u.MotDePasse, &u.TOTP, &u.TOTPDernier, &u.Generation, &d, &u.CreeLe, &u.ConnecteLe, &u.Theme, &sa, &u.Menu, &u.Langue, &u.Perimetre, &u.SujetOIDC, &u.Periode, &u.VueAccueil, &u.VueConteneurs, &u.VueAlertes, &fo, &u.Apparence)
	u.Desactive, u.SansAides, u.Formes = d != 0, sa != 0, fo != 0
	return u, err
}

// LireUtilisateur par son nom.
func LireUtilisateur(ctx context.Context, db *sql.DB, nom string) (Utilisateur, error) {
	u, err := scannerUtilisateur(db.QueryRowContext(ctx, `SELECT `+colonnesUtilisateur+` FROM utilisateurs WHERE nom = ?`, nom))
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrUtilisateurInconnu
	}
	return u, err
}

// LireUtilisateurID par son numéro.
func LireUtilisateurID(ctx context.Context, db *sql.DB, id int64) (Utilisateur, error) {
	u, err := scannerUtilisateur(db.QueryRowContext(ctx, `SELECT `+colonnesUtilisateur+` FROM utilisateurs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrUtilisateurInconnu
	}
	return u, err
}

// ListerUtilisateurs : tous les comptes (quelques-uns au plus).
func ListerUtilisateurs(ctx context.Context, db *sql.DB) ([]Utilisateur, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+colonnesUtilisateur+` FROM utilisateurs ORDER BY nom`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Utilisateur
	for rows.Next() {
		u, err := scannerUtilisateur(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// NombreUtilisateurs : 0 = le premier admin reste à créer.
func NombreUtilisateurs(ctx context.Context, db *sql.DB) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM utilisateurs`).Scan(&n)
	return n, err
}

// CreerUtilisateur ajoute un compte. Sa 2FA sera créée à sa première
// connexion (obligatoire avant tout accès).
func CreerUtilisateur(ctx context.Context, db *sql.DB, nom, role, mdp, qui, adresse string, t time.Time) error {
	if err := errors.Join(VerifierNom(nom), verifierRole(role), VerifierSimple(mdp, nom)); err != nil {
		return err
	}
	e, err := Empreinte(mdp)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	// Nom déjà pris : vérifié dans la transaction (la base n'a qu'une
	// connexion : une lecture hors de la transaction se bloquerait).
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM utilisateurs WHERE nom = ?`, nom).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errors.New("ce nom existe déjà")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO utilisateurs(nom, role, mot_de_passe, cree_le) VALUES (?, ?, ?, ?)`,
		nom, role, e, t.Unix()); err != nil {
		return err
	}
	if err := auditer(ctx, tx, qui, "utilisateur_creer", nom, "", "role="+role, adresse, t); err != nil {
		return err
	}
	return tx.Commit()
}

// modifier : une mise à jour d'un compte + son audit, en une transaction.
// fermer = true ferme toutes les sessions du compte (generation + 1).
func modifier(ctx context.Context, db *sql.DB, nom, action, avant, apres, qui, adresse string, t time.Time,
	fermer bool, req string, args ...any) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	res, err := tx.ExecContext(ctx, req, append(args, nom)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUtilisateurInconnu
	}
	if fermer {
		if _, err := tx.ExecContext(ctx, `UPDATE utilisateurs SET generation = generation + 1 WHERE nom = ?`, nom); err != nil {
			return err
		}
	}
	if err := auditer(ctx, tx, qui, action, nom, avant, apres, adresse, t); err != nil {
		return err
	}
	if err := verifierUnAdmin(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// verifierUnAdmin : refuse toute modification qui laisserait zéro admin
// actif avec sa 2FA (on ne peut pas s'enfermer dehors par erreur).
func verifierUnAdmin(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM utilisateurs WHERE role = 'admin' AND desactive = 0`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrDernierAdmin
	}
	return nil
}

// DefinirMotDePasse change le mot de passe et ferme les sessions du compte.
func DefinirMotDePasse(ctx context.Context, db *sql.DB, nom, mdp, qui, adresse string, t time.Time) error {
	if err := VerifierSimple(mdp, nom); err != nil {
		return err
	}
	e, err := Empreinte(mdp)
	if err != nil {
		return err
	}
	return modifier(ctx, db, nom, "utilisateur_mot_de_passe", "", "***", qui, adresse, t, true,
		`UPDATE utilisateurs SET mot_de_passe = ? WHERE nom = ?`, e)
}

// DefinirTOTP enregistre le secret (déjà chiffré) et le pas du code qui l'a
// confirmé ; les autres sessions du compte sont fermées.
func DefinirTOTP(ctx context.Context, db *sql.DB, nom, secretChiffre string, pas int64, qui, adresse string, t time.Time) error {
	return modifier(ctx, db, nom, "utilisateur_2fa", "", "nouvelle 2FA", qui, adresse, t, true,
		`UPDATE utilisateurs SET totp = ?, totp_dernier = ? WHERE nom = ?`, secretChiffre, pas)
}

// DefinirTOTPSession : comme DefinirTOTP, demandé depuis une session. u :
// compte tel que la session le connaît ; refusé s'il a changé depuis (repris
// en main par une commande, par exemple, SPEC § 310).
func DefinirTOTPSession(ctx context.Context, db *sql.DB, u Utilisateur, secretChiffre string, pas int64, qui, adresse string, t time.Time) error {
	err := modifier(ctx, db, u.Nom, "utilisateur_2fa", "", "nouvelle 2FA", qui, adresse, t, true,
		`UPDATE utilisateurs SET totp = ?, totp_dernier = ? WHERE desactive = 0 AND generation = ? AND nom = ?`, secretChiffre, pas, u.Generation)
	if errors.Is(err, ErrUtilisateurInconnu) {
		return ErrCompteChange
	}
	return err
}

// ReinitialiserTOTP efface la 2FA : le compte devra la recréer à sa
// prochaine connexion (après son mot de passe).
func ReinitialiserTOTP(ctx context.Context, db *sql.DB, nom, qui, adresse string, t time.Time) error {
	return modifier(ctx, db, nom, "utilisateur_2fa_reinitialiser", "", "", qui, adresse, t, true,
		`UPDATE utilisateurs SET totp = '', totp_dernier = 0 WHERE nom = ?`)
}

// DefinirRole change le rôle (refusé s'il ne reste plus d'admin). Un rôle
// qui change ferme les sessions du compte (generation + 1) : revue du 10/12
// (SPEC § 181), une session ouverte avec les droits d'avant (par exemple
// une connexion unique sans 2FA d'un compte lecture) ne garde rien après
// une promotion.
func DefinirRole(ctx context.Context, db *sql.DB, nom, role, qui, adresse string, t time.Time) error {
	if err := verifierRole(role); err != nil {
		return err
	}
	u, err := LireUtilisateur(ctx, db, nom)
	if err != nil {
		return err
	}
	// Un administrateur n'a pas de périmètre (SPEC § 176) : retiré.
	if err := modifier(ctx, db, nom, "utilisateur_role", u.Role, role, qui, adresse, t, u.Role != role,
		`UPDATE utilisateurs SET role = ?, perimetre = CASE WHEN ? = 'admin' THEN '' ELSE perimetre END WHERE nom = ?`, role, role); err != nil {
		return err
	}
	// Un rôle fixé après coup remplace un changement en attente de
	// confirmation : son annulation automatique ne doit pas écraser cette
	// décision (relecture du 21/11). Pour son propre rôle, la console
	// recrée l'attente juste après.
	_, err = db.ExecContext(ctx, `DELETE FROM a_confirmer WHERE quoi = ?`, "role:"+nom)
	return err
}

// DefinirDesactive active ou désactive un compte (sessions fermées).
func DefinirDesactive(ctx context.Context, db *sql.DB, nom string, desactive bool, qui, adresse string, t time.Time) error {
	v, act := 0, "utilisateur_activer"
	if desactive {
		v, act = 1, "utilisateur_desactiver"
	}
	return modifier(ctx, db, nom, act, "", "", qui, adresse, t, true, `UPDATE utilisateurs SET desactive = ? WHERE nom = ?`, v)
}

// SupprimerUtilisateur efface un compte (jamais le dernier admin).
func SupprimerUtilisateur(ctx context.Context, db *sql.DB, nom, qui, adresse string, t time.Time) error {
	if err := modifier(ctx, db, nom, "utilisateur_supprimer", "", "", qui, adresse, t, false,
		`DELETE FROM utilisateurs WHERE nom = ?`); err != nil {
		return err
	}
	// Changement de rôle en attente de confirmation (revue du 28/11) :
	// retiré aussi, sinon son annulation automatique visait un compte
	// supprimé (ou un compte recréé plus tard sous le même nom).
	_, err := db.ExecContext(ctx, `DELETE FROM a_confirmer WHERE quoi = ?`, "role:"+nom)
	return err
}

// NoterConnexion : date de la dernière connexion, quel que soit le moyen
// (code, passkey, code de secours, connexion unique ; SPEC § 488).
func NoterConnexion(ctx context.Context, db *sql.DB, id int64, t time.Time) error {
	_, err := db.ExecContext(ctx, `UPDATE utilisateurs SET connecte_le = ? WHERE id = ? AND connecte_le < ?`, t.Unix(), id, t.Unix())
	return err
}

// NoterPasTOTP enregistre le pas d'un code accepté. La condition
// « totp_dernier < pas » rend le rejeu impossible même avec deux requêtes
// simultanées : une seule réussit.
func NoterPasTOTP(ctx context.Context, db *sql.DB, id, pas int64, t time.Time) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE utilisateurs SET totp_dernier = ?, connecte_le = ? WHERE id = ? AND totp_dernier < ?`,
		pas, t.Unix(), id, pas)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ThemesUtilisateur : thèmes qu'un utilisateur peut choisir.
var ThemesUtilisateur = map[string]bool{"clair": true, "sombre": true, "auto": true}

// DefinirTheme : thème de l'interface choisi par un utilisateur (simple
// préférence d'affichage : pas d'audit).
func DefinirTheme(ctx context.Context, db *sql.DB, id int64, theme string) error {
	if !ThemesUtilisateur[theme] {
		return errors.New("thème inconnu")
	}
	_, err := db.ExecContext(ctx, `UPDATE utilisateurs SET theme = ? WHERE id = ?`, theme, id)
	return err
}

// ApparencesUtilisateur : apparences de l'interface qu'un compte peut
// choisir (SPEC § 253, 290, 613) ; « » = classique.
var ApparencesUtilisateur = map[string]bool{
	"": true, "ardoise": true, "sobre": true, "editorial": true,
	"boreal": true, "terminal": true, "prune": true, "encre": true, "leazone": true,
}

// DefinirApparence : apparence de l'interface choisie par un compte (simple
// préférence d'affichage : pas d'audit).
func DefinirApparence(ctx context.Context, db *sql.DB, id int64, apparence string) error {
	if !ApparencesUtilisateur[apparence] {
		return errors.New("apparence inconnue")
	}
	_, err := db.ExecContext(ctx, `UPDATE utilisateurs SET apparence = ? WHERE id = ?`, apparence, id)
	return err
}

// DefinirLangue : langue de l'interface choisie par un utilisateur (« fr »,
// « en », ou « » pour suivre le navigateur ; simple préférence : pas
// d'audit).
func DefinirLangue(ctx context.Context, db *sql.DB, id int64, langue string) error {
	if langue != "" && !i18n.Valide(langue) {
		return errors.New("langue inconnue")
	}
	_, err := db.ExecContext(ctx, `UPDATE utilisateurs SET langue = ? WHERE id = ?`, langue, id)
	return err
}

// IntegrationsCachees : cartes de la page Intégrations cachées par ce compte
// (liste JSON des clés, ” = aucune ; SPEC § 259.4).
func IntegrationsCachees(ctx context.Context, db *sql.DB, id int64) (string, error) {
	var s string
	err := db.QueryRowContext(ctx, `SELECT integrations_cachees FROM utilisateurs WHERE id = ?`, id).Scan(&s)
	return s, err
}

// DefinirIntegrationsCachees : simple préférence d'affichage (rien n'est
// arrêté) : pas d'audit. 8 Kio au plus (une centaine de clés).
func DefinirIntegrationsCachees(ctx context.Context, db *sql.DB, id int64, liste string) error {
	if len(liste) > 8192 {
		return errors.New("liste des cartes cachées trop longue")
	}
	_, err := db.ExecContext(ctx, `UPDATE utilisateurs SET integrations_cachees = ? WHERE id = ?`, liste, id)
	return err
}

// DefinirMenu : menu réorganisé (JSON déjà vérifié par la console ; simple
// préférence d'affichage : pas d'audit). 4 Kio au plus.
func DefinirMenu(ctx context.Context, db *sql.DB, id int64, menu string) error {
	if len(menu) > 4096 {
		return errors.New("menu trop long")
	}
	_, err := db.ExecContext(ctx, `UPDATE utilisateurs SET menu = ? WHERE id = ?`, menu, id)
	return err
}

// DefinirFormes : signes en plus des couleurs (SPEC § 248.6) ; simple
// préférence d'affichage : pas d'audit.
func DefinirFormes(ctx context.Context, db *sql.DB, id int64, formes bool) error {
	v := 0
	if formes {
		v = 1
	}
	_, err := db.ExecContext(ctx, `UPDATE utilisateurs SET formes = ? WHERE id = ?`, v, id)
	return err
}

// DefinirAides : aides de l'interface affichées ou masquées (simple
// préférence d'affichage : pas d'audit).
func DefinirAides(ctx context.Context, db *sql.DB, id int64, sans bool) error {
	v := 0
	if sans {
		v = 1
	}
	_, err := db.ExecContext(ctx, `UPDATE utilisateurs SET sans_aides = ? WHERE id = ?`, v, id)
	return err
}
