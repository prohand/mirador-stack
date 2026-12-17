// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mirador-stack/internal/server/alertes"
)

// RenommerCibleDestinataires : un site ou un groupe renommé (« site:X »)
// est remplacé dans les destinataires des notifications, dans la
// transaction du renommage (revue du 16/12, SPEC § 230). Le document est
// relu tel quel (JSON générique, nombres gardés) : seul le champ « cible »
// change, les secrets des canaux ne sont ni lus ni réécrits autrement.
// Fusion : un destinataire devenu identique à un autre est retiré.
func RenommerCibleDestinataires(ctx context.Context, tx *sql.Tx, ancienne, nouvelle string) (int, error) {
	var v string
	err := tx.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleReglages).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	dec := json.NewDecoder(strings.NewReader(v))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return 0, fmt.Errorf("réglages des notifications abîmés en base : %w", err)
	}
	liste, _ := doc["destinataires"].([]any)
	n := 0
	vus := map[string]bool{}
	garde := make([]any, 0, len(liste))
	for _, e := range liste {
		d, ok := e.(map[string]any)
		if ok && d["cible"] == ancienne {
			d["cible"] = nouvelle
			n++
		}
		if ok {
			k := fmt.Sprint(d["cible"], "\x00", d["canal"], "\x00", d["adresse"])
			if vus[k] {
				continue // fusion : déjà présent pour la nouvelle cible
			}
			vus[k] = true
		}
		garde = append(garde, e)
	}
	if n == 0 {
		return 0, nil
	}
	doc["destinataires"] = garde
	b, err := json.Marshal(doc)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reglages SET valeur = ? WHERE cle = ?`, string(b), cleReglages); err != nil {
		return 0, err
	}
	return n, alertes.Incrementer(ctx, tx, "notif")
}

// CompterCibleDestinataires : destinataires de cette cible (« site:X »).
func CompterCibleDestinataires(ctx context.Context, db *sql.DB, cible string) int {
	r, err := LireReglages(ctx, db)
	if err != nil {
		return 0
	}
	n := 0
	for _, d := range r.Destinataires {
		if d.Cible == cible {
			n++
		}
	}
	return n
}
