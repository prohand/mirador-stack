// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Notes libres d'une machine (demande du 20/12, SPEC § 248.1) : rôle,
// emplacement, contact, où trouver un mot de passe… Texte brut, jamais
// interprété (échappé à l'affichage comme tout le reste). Lues à part de
// InfoMachine : la liste des machines, gardée en mémoire, ne les porte pas.

// NotesMax : longueur maximale (caractères).
const NotesMax = 4000

// Notes : texte, date de la dernière modification et son auteur.
type Notes struct {
	Texte string
	Le    time.Time // zéro : jamais écrites
	Par   string
}

// LireNotes : notes de la machine (vides si aucune).
func LireNotes(ctx context.Context, db *sql.DB, id int64) (Notes, error) {
	var n Notes
	var le int64
	err := db.QueryRowContext(ctx, `SELECT notes, notes_le, notes_par FROM machines WHERE id = ?`, id).Scan(&n.Texte, &le, &n.Par)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrMachineInconnue
	}
	if le > 0 {
		n.Le = time.Unix(le, 0)
	}
	return n, err
}

// nettoyerNotes : fins de ligne unifiées, espaces de fin retirés,
// caractères de contrôle refusés (sauf tabulation et retour à la ligne).
func nettoyerNotes(texte string) (string, error) {
	texte = strings.ReplaceAll(texte, "\r\n", "\n")
	texte = strings.TrimSpace(texte)
	if !utf8.ValidString(texte) {
		return "", errors.New("notes : texte illisible (UTF-8 invalide)")
	}
	if n := utf8.RuneCountInString(texte); n > NotesMax {
		return "", fmt.Errorf("notes trop longues : %d caractères, %d au plus", n, NotesMax)
	}
	for _, r := range texte {
		if r < 0x20 && r != '\n' && r != '\t' {
			return "", errors.New("notes : caractère de contrôle refusé")
		}
	}
	return texte, nil
}

// DefinirNotes remplace les notes de la machine. Le journal d'audit garde
// seulement la longueur (pas le texte : il peut dire où trouver un mot de
// passe, et l'audit est lu par plus de monde).
func DefinirNotes(ctx context.Context, db *sql.DB, nom, texte, qui string, maintenant time.Time) error {
	texte, err := nettoyerNotes(texte)
	if err != nil {
		return err
	}
	apres := "vides"
	if texte != "" {
		apres = fmt.Sprintf("%d caractères", utf8.RuneCountInString(texte))
	}
	return changer(ctx, db, nom, qui, "machine_notes", apres, maintenant, func(tx *sql.Tx, id int64) error {
		_, err := tx.ExecContext(ctx, `UPDATE machines SET notes = ?, notes_le = ?, notes_par = ? WHERE id = ?`,
			texte, maintenant.Unix(), qui, id)
		return err
	})
}

// ToutesNotes : notes de toutes les machines qui en ont (export de la
// configuration), par nom.
func ToutesNotes(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom, notes FROM machines WHERE notes <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var nom, texte string
		if err := rows.Scan(&nom, &texte); err != nil {
			return out, err
		}
		out[nom] = texte
	}
	return out, rows.Err()
}
