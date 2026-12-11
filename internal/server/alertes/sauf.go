// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Machines exclues d'une règle (« sauf pour », SPEC § 202, demande du
// 11/12 : « une règle peut-elle être désactivée pour un seul hôte ? »).
//
// La liste est rangée à part de la règle (réglage « alertes.sauf ») : elle
// vaut aussi pour les règles livrées, importées et gérées par un modèle,
// que le modèle réécrit sans la perdre. Le moteur ignore les séries dont
// l'étiquette instance est dans la liste ; le PromQL de la règle ne
// change pas. Pas de durée limite (à la différence d'un silence).

const cleSauf = "alertes.sauf"

// Bornes : assez pour un parc de PME, et la liste reste petite en mémoire.
const (
	SaufMaxParRegle = 200
	saufMaxRegles   = 500
	saufTailleNom   = 200 // une instance peut être une URL ou ip:port
)

// LireSauf : règle → machines exclues (vide si aucune).
func LireSauf(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleSauf).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string][]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string][]string{}
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		return nil, fmt.Errorf("liste des machines exclues abîmée : %w", err)
	}
	return m, nil
}

// NettoyerSauf : noms retenus (espaces retirés, doublons et lignes vides
// enlevés, triés) ou erreur si un nom est invalide.
func NettoyerSauf(noms []string) ([]string, error) {
	var out []string
	for _, n := range noms {
		n = strings.TrimSpace(n)
		if n == "" || slices.Contains(out, n) {
			continue
		}
		if len(n) > saufTailleNom || strings.IndexFunc(n, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
			return nil, fmt.Errorf("nom de machine %q invalide (sans espace, %d caractères au plus)", borner(n, 40), saufTailleNom)
		}
		out = append(out, n)
	}
	if len(out) > SaufMaxParRegle {
		return nil, fmt.Errorf("%d machines exclues au plus par règle", SaufMaxParRegle)
	}
	slices.Sort(out)
	return out, nil
}

// ReglerSauf remplace la liste des machines exclues d'une règle (vide :
// plus aucune). Audit avec l'avant / l'après ; le compteur « regles » est
// augmenté pour que le moteur relise la liste.
func ReglerSauf(ctx context.Context, db *sql.DB, regle string, machines []string, qui string, t time.Time) error {
	if !reNom.MatchString(regle) {
		return errors.New("nom de règle invalide")
	}
	machines, err := NettoyerSauf(machines)
	if err != nil {
		return err
	}
	m, err := LireSauf(ctx, db)
	if err != nil {
		return err
	}
	avant := strings.Join(m[regle], ", ")
	if len(machines) == 0 {
		delete(m, regle)
	} else {
		if _, ok := m[regle]; !ok && len(m) >= saufMaxRegles {
			return fmt.Errorf("%d règles avec exclusions au plus", saufMaxRegles)
		}
		m[regle] = machines
	}
	apres := strings.Join(machines, ", ")
	if avant == apres {
		return nil // rien ne change : pas de ligne d'audit
	}
	b, _ := json.Marshal(m)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleSauf, string(b), t.Unix(), qui); err != nil {
		return err
	}
	if err := audit(ctx, tx, t.Unix(), qui, "regle_sauf", regle, avant, apres); err != nil {
		return err
	}
	if err := Incrementer(ctx, tx, "regles"); err != nil {
		return err
	}
	return tx.Commit()
}
