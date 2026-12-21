// SPDX-License-Identifier: GPL-3.0-or-later

package entrants

import (
	"context"
	"database/sql"
	"time"
)

// Essai depuis l'interface (demande du 21/12, SPEC § 259.2) : bouton
// « Tester » de la carte d'un webhook entrant, sur la page Intégrations.
// Une fausse alerte est ouverte comme si l'outil l'avait envoyée (même
// gravité par défaut, mêmes règles, mêmes notifications), puis fermée
// toute seule après DureeEssai par Nettoyer. Plus besoin de curl pour voir
// que la chaîne marche jusqu'au téléphone.

// CleEssai : clé de l'alerte d'essai (une seule à la fois par webhook :
// un deuxième essai repousse la fin de la première).
const CleEssai = "essai-interface"

// DureeEssai : l'alerte d'essai se ferme seule après ce temps (assez pour
// passer le délai des règles et recevoir « ouverte » puis « terminée »).
const DureeEssai = 3 * time.Minute

// Essai : ouvre l'alerte d'essai du webhook et note le message. Un webhook
// désactivé est refusé (ErrInactif) : il refuserait aussi un vrai message.
func Essai(ctx context.Context, db *sql.DB, w Webhook, titre string, t time.Time) error {
	if !w.Actif {
		return ErrInactif
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	titre = couper(propre(titre), 200)
	if _, err := tx.ExecContext(ctx, `INSERT INTO webhooks_entrants_alertes(webhook_id, cle, titre, source, gravite, texte, depuis, vu_le, expire_le, ferme_le)
		VALUES (?, ?, ?, 'mirador', ?, '', ?, ?, ?, 0) ON CONFLICT(webhook_id, cle) DO UPDATE SET titre = excluded.titre,
		gravite = excluded.gravite, depuis = CASE WHEN ferme_le = 0 THEN depuis ELSE excluded.depuis END, vu_le = excluded.vu_le,
		expire_le = excluded.expire_le, ferme_le = 0`, w.ID, CleEssai, titre, w.Gravite, t.Unix(), t.Unix(), t.Add(DureeEssai).Unix()); err != nil {
		return err
	}
	if err := noterRecuTx(ctx, tx, w.ID, Recu{Le: t, Statut: 200, Source: "mirador", Resume: titre, Effet: EffetOuverte + " (essai)"}); err != nil {
		return err
	}
	return tx.Commit()
}
