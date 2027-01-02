// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"mirador-stack/internal/server/secrets"
	essais "mirador-stack/internal/sondes"
)

// Supprimer un groupe (SPEC § 617) : ce qui ne sert qu'à lui part avec, comme à
// la suppression d'une machine. Gardé, un groupe recréé au même nom le
// retrouvait sans le vouloir. Ne sont pas touchés, seulement signalés : les
// comptes limités (un périmètre vidé montrerait tout le parc), les exclusions
// des règles, les tableaux et les destinataires des notifications.

// supprimerGroupe : tout ou rien, avec la liste déjà allégée du groupe.
// Renvoie le nombre d'éléments supprimés avec lui.
func (c *Console) supprimerGroupe(ctx context.Context, l ListesMachines, groupe string, q *req) (int, error) {
	avant := c.lireListes(ctx)
	cible, n := "groupe:"+groupe, 0
	err := c.dansTx(ctx, func(tx *sql.Tx) error {
		if err := groupeInutilise(ctx, tx, groupe, q.t.Unix()); err != nil {
			return err
		}
		// Chaque élément a sa ligne dans le journal, avec ce qu'il contenait.
		for _, x := range []struct{ action, lire, effacer, cle string }{
			{"maintenances_supprime", `SELECT CAST(id AS TEXT), json_object('cible', cible, 'debut', debut, 'fin', fin, 'recurrence', recurrence, 'commentaire', commentaire)
				FROM maintenances WHERE cible = ?`, `DELETE FROM maintenances WHERE cible = ?`, cible},
			{"dependances_supprime", `SELECT CAST(id AS TEXT), json_object('enfant', enfant, 'parent', parent, 'commentaire', commentaire)
				FROM dependances WHERE enfant = ?`, `DELETE FROM dependances WHERE enfant = ?`, cible},
			{"modele_retire", `SELECT portee || ' ' || modele, parametres || ' ' || listes
				FROM modeles_attribues WHERE portee = ?`, `DELETE FROM modeles_attribues WHERE portee = ?`, cible},
			{"config_agent", `SELECT substr(cle, 14), valeur FROM reglages WHERE cle = ?`, `DELETE FROM reglages WHERE cle = ?`, "config_agent:" + cible},
		} {
			ls, err := lirePaires(ctx, tx, x.lire, x.cle)
			if err != nil {
				return err
			}
			for _, e := range ls {
				contenu := e[1]
				if x.action == "config_agent" {
					contenu = secrets.MasquerConfig(contenu)
				}
				if err := Auditer(ctx, tx, q.qui(), x.action, e[0], essais.JSONSansSecret(contenu), "", q.ip.String(), q.t); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, x.effacer, x.cle); err != nil {
				return err
			}
			n += len(ls)
		}
		// Maintenances et dépendances relues au prochain passage.
		if _, err := tx.ExecContext(ctx, `INSERT INTO generations(nom, valeur) VALUES ('sourdine', 1)
			ON CONFLICT(nom) DO UPDATE SET valeur = valeur + 1`); err != nil {
			return err
		}
		return ecrireListesAvec(ctx, tx, avant, l, q)
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// groupeInutilise : erreur si une machine ou un ajout en attente porte encore
// le groupe (vérifié dans la transaction : rien n'est effacé dans le doute).
func groupeInutilise(ctx context.Context, tx *sql.Tx, groupe string, maintenant int64) error {
	var nom string
	switch err := tx.QueryRowContext(ctx, `SELECT nom FROM machines WHERE groupe = ? ORDER BY nom LIMIT 1`, groupe).Scan(&nom); {
	case err == nil:
		return erreurListe("groupe", " %q utilisé par %s : changer d'abord ses machines", groupe, nom)
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM jetons_enrolement WHERE groupe = ? AND expire_le > ?
		AND parent_id = 0 AND (utilisations_max > 0 OR utilise_le = 0)`, groupe, maintenant).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("groupe %q choisi pour une machine en cours d'ajout : attendre qu'elle arrive, ou révoquer son jeton", groupe)
	}
	return nil
}

// lirePaires : deux colonnes de texte, lues en entier avant d'écrire.
func lirePaires(ctx context.Context, tx *sql.Tx, requete, cle string) ([][2]string, error) {
	rows, err := tx.QueryContext(ctx, requete, cle)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var p [2]string
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
