// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	essais "mirador-stack/internal/sondes"
)

// Nettoyage des adresses déjà gardées (SPEC § 304). Les versions d'avant
// écrivaient l'adresse entière d'une sonde dans le journal d'audit, dans les
// textes des alertes et dans l'historique des envois, lisibles avec un
// compte en lecture. Au premier démarrage, ces textes sont remplacés par les
// mêmes sans identifiants, requête ni ancre. Les étiquettes des alertes ne
// changent pas : une alerte en cours reste la même, acquittement compris.
//
// Fait une seule fois (marque dans « reglages ») ; une base restaurée d'une
// sauvegarde d'avant n'a pas la marque : elle est nettoyée aussi. Coût : par
// paquets de 500 lignes, seulement celles qui contiennent « :// ».

const (
	cleAdressesNettoyees = "adresses_nettoyees"
	paquetAdresses       = 500
)

// tableAdresses : une table à nettoyer. Les requêtes sont écrites ici, en
// entier ; lire : id, étiquettes (ou vide) et deux textes.
type tableAdresses struct {
	lire, ecrire string
	propre       func(etiquettes, texte string) string
}

var tablesAdresses = []tableAdresses{
	{ // journal d'audit : sondes, configuration (exporteurs), modèles
		lire: `SELECT id, '', avant, apres FROM audit WHERE id > ? AND (action IN ('sondes', 'config_agent') OR action LIKE 'modele\_%' ESCAPE '\')
			AND (avant LIKE '%://%' OR apres LIKE '%://%') ORDER BY id LIMIT ?`,
		ecrire: `UPDATE audit SET avant = ?, apres = ? WHERE id = ?`,
		propre: func(_, texte string) string { return essais.JSONSansSecret(texte) },
	},
	{ // textes des alertes, en cours et finies
		lire:   `SELECT id, etiquettes, resume, description FROM alertes WHERE id > ? AND (resume LIKE '%://%' OR description LIKE '%://%') ORDER BY id LIMIT ?`,
		ecrire: `UPDATE alertes SET resume = ?, description = ? WHERE id = ?`,
		propre: func(etiquettes, texte string) string {
			var etq labels.Labels
			if etq.UnmarshalJSON([]byte(etiquettes)) != nil {
				return essais.TexteSansSecret(texte)
			}
			// Adresse exacte d'abord ; puis ce qui a pu être coupé.
			a := alertes.Alerte{Etiquettes: etq, Resume: texte}
			a.SansSecret()
			if a.Resume == texte && essais.CibleSansSecret(etq.Get("cible")) == etq.Get("cible") {
				return texte // rien à cacher : un autre lien du texte reste entier
			}
			return essais.TexteSansSecret(a.Resume)
		},
	},
	{ // historique des envois
		lire:   `SELECT id, '', groupe, texte FROM envois WHERE id > ? AND (groupe LIKE '%://%' OR texte LIKE '%://%') ORDER BY id LIMIT ?`,
		ecrire: `UPDATE envois SET groupe = ?, texte = ? WHERE id = ?`,
		propre: func(_, texte string) string { return essais.TexteSansSecret(texte) },
	},
}

// nettoyerAdresses : le nettoyage, s'il n'a pas déjà été fait. Renvoie le
// nombre de lignes changées.
func nettoyerAdresses(ctx context.Context, db *sql.DB, maintenant time.Time) (int, error) {
	var fait string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleAdressesNettoyees).Scan(&fait)
	if err == nil {
		return 0, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	total := 0
	for _, t := range tablesAdresses {
		dernier := int64(0)
		for {
			n, suivant, err := nettoyerPaquet(ctx, db, t, dernier)
			total += n
			if err != nil {
				return total, err
			}
			if suivant == dernier {
				break
			}
			dernier = suivant
		}
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, '"oui"', ?, 'mirador')`,
		cleAdressesNettoyees, maintenant.Unix())
	return total, err
}

// nettoyerPaquet : les lignes qui suivent « apres ». Renvoie le nombre de
// lignes changées et le dernier numéro lu (« apres » : il n'y en a plus).
func nettoyerPaquet(ctx context.Context, db *sql.DB, t tableAdresses, apres int64) (int, int64, error) {
	type ligne struct {
		id   int64
		a, b string
	}
	rows, err := db.QueryContext(ctx, t.lire, apres, paquetAdresses)
	if err != nil {
		return 0, apres, err
	}
	defer rows.Close()
	var changees []ligne
	dernier := apres
	for rows.Next() {
		var etq string
		var l ligne
		if err := rows.Scan(&l.id, &etq, &l.a, &l.b); err != nil {
			return 0, apres, err
		}
		dernier = l.id
		if a, b := t.propre(etq, l.a), t.propre(etq, l.b); a != l.a || b != l.b {
			changees = append(changees, ligne{l.id, a, b})
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, apres, err
	}
	if len(changees) == 0 {
		return 0, dernier, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, apres, err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for _, l := range changees {
		if _, err := tx.ExecContext(ctx, t.ecrire, l.a, l.b, l.id); err != nil {
			return 0, apres, err
		}
	}
	return len(changees), dernier, tx.Commit()
}
