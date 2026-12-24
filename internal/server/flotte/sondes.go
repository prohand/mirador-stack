// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	essais "mirador-stack/internal/sondes"
)

// Sondes de services (SPEC § 48) : une seule liste, gardée en base
// (réglage « sondes »). Chaque sonde est faite « depuis » le serveur ou un
// collecteur ; la part d'un collecteur lui est envoyée dans sa
// configuration (clé collecteur.services).

const cleSondes = "sondes"

// LireSondes : toutes les sondes, triées par nom.
func LireSondes(ctx context.Context, db *sql.DB) ([]essais.Sonde, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleSondes).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []essais.Sonde
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return nil, fmt.Errorf("réglage « sondes » illisible : %w", err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nom < out[j].Nom })
	return out, nil
}

// EnregistrerSondes : liste complète, vérifiée (réglages, noms uniques,
// « depuis » = serveur ou collecteur approuvé) ; audit ; collecteurs
// prévenus (configuration en direct).
func EnregistrerSondes(ctx context.Context, db *sql.DB, liste []essais.Sonde, qui string, maintenant time.Time) error {
	if len(liste) > essais.MaxSondes {
		return fmt.Errorf("%d sondes au plus", essais.MaxSondes)
	}
	collecteurs, err := Collecteurs(ctx, db)
	if err != nil {
		return err
	}
	permis := map[string]bool{essais.ServeurLocal: true}
	for _, c := range collecteurs {
		permis[c] = true
	}
	noms := map[string]bool{}
	for i := range liste {
		s := &liste[i]
		if err := s.Valider(); err != nil {
			return err
		}
		if !permis[s.Depuis] {
			return fmt.Errorf("sonde %s : « %s » n'est ni le serveur ni un collecteur approuvé", s.Nom, s.Depuis)
		}
		if noms[s.Nom] {
			return fmt.Errorf("deux sondes s'appellent %s", s.Nom)
		}
		noms[s.Nom] = true
	}
	avant, _ := LireSondes(ctx, db)
	brutAvant, _ := json.Marshal(avant)
	brut, err := json.Marshal(liste)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleSondes, string(brut), maintenant.Unix(), qui); err != nil {
		return err
	}
	// Audit sans secret (SPEC § 304) : le journal se lit et s'exporte avec un
	// compte en lecture ; les adresses y sont sans identifiants ni requête.
	if err := audit(ctx, tx, maintenant.Unix(), qui, "sondes", "", essais.JSONSansSecret(string(brutAvant)), essais.JSONSansSecret(string(brut)), ""); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	SignalerConfig()
	return nil
}

// sondesDe : sondes faites depuis ce collecteur.
func sondesDe(ctx context.Context, db *sql.DB, collecteur string) ([]essais.Sonde, error) {
	toutes, err := LireSondes(ctx, db)
	if err != nil {
		return nil, err
	}
	var out []essais.Sonde
	for _, s := range toutes {
		// En pause (SPEC § 244) : pas envoyée (le collecteur ne la fait
		// pas, et un ancien refuserait le champ « pause »).
		if s.Depuis == collecteur && s.Depuis != essais.ServeurLocal && !s.Pause {
			s.Machine = "" // rangement côté serveur : le collecteur n'en a pas besoin (et un ancien refuserait la clé)
			out = append(out, s)
		}
	}
	return out, nil
}

// CollecteurSite : collecteur approuvé et son site.
type CollecteurSite struct{ Nom, Site string }

// CollecteursSites : collecteurs approuvés, par site puis par nom.
func CollecteursSites(ctx context.Context, db *sql.DB) ([]CollecteurSite, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom, site FROM machines WHERE type = 'collecteur' AND statut = 'approuvee' ORDER BY site, nom`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CollecteurSite
	for rows.Next() {
		var c CollecteurSite
		if err := rows.Scan(&c.Nom, &c.Site); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
