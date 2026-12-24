// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/web"
)

// Renouvellement automatique des tokens d'agent (SPEC § 196) : un token de
// plus de AgeRenouvellement est remplacé à la demande de l'agent (une fois
// par jour). Sans risque de blocage :
//  1. le serveur crée le nouveau token et le remet dans la réponse ; l'ancien
//     reste valable ;
//  2. l'agent l'écrit sur son disque puis redémarre sur place ;
//  3. au premier usage du nouveau, l'ancien expire dans 24 h
//     (ingestion.ConfirmerRenouvellement).
//
// Réponse perdue, disque plein, agent arrêté avant l'écriture : l'ancien
// marche toujours ; à la demande suivante, le token remis mais jamais
// utilisé est révoqué et un autre est remis.
//
// Seuls les agents qui le demandent sont concernés : un token donné à
// Telegraf ou à un script (« Nouveau token ») n'est jamais changé.

// AgeRenouvellement : âge à partir duquel un token est renouvelé.
const AgeRenouvellement = 90 * 24 * time.Hour

// ErrDejaRemplace : renouvellement demandé avec un token dont le
// remplaçant sert déjà : le token a peut-être été copié.
var ErrDejaRemplace = errors.New("token déjà remplacé par un autre, qui sert déjà")

// RenouvelerToken : nouveau token pour la machine si le token présenté
// (son empreinte) a plus de AgeRenouvellement ; "" sinon.
func RenouvelerToken(ctx context.Context, db *sql.DB, machine int64, actuel [32]byte, adresse string, maintenant time.Time) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }() // sans effet après Commit
	var id, creeLe, expireLe int64
	err = tx.QueryRowContext(ctx, `SELECT id, cree_le, expire_le FROM tokens WHERE empreinte = ? AND machine_id = ? AND revoque_le = 0`,
		actuel[:], machine).Scan(&id, &creeLe, &expireLe)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil // révoqué entre-temps : la requête suivante sera refusée
	}
	if err != nil {
		return "", err
	}
	// Déjà remplacé : l'agent qui a reçu le nouveau ne revient pas avec
	// l'ancien. Quelqu'un d'autre a donc pu le demander (SPEC § 314).
	if expireLe != 0 {
		return "", ErrDejaRemplace
	}
	// Encore récent : rien.
	if maintenant.Sub(time.Unix(creeLe, 0)) < AgeRenouvellement {
		return "", nil
	}
	// Remis mais jamais utilisé (réponse perdue, écriture ratée) : révoqué.
	if _, err := tx.ExecContext(ctx, `UPDATE tokens SET revoque_le = ? WHERE remplace_id = ? AND revoque_le = 0`, maintenant.Unix(), id); err != nil {
		return "", err
	}
	token, err := NouveauToken()
	if err != nil {
		return "", err
	}
	e := ingestion.Empreinte(token)
	if _, err := tx.ExecContext(ctx, `INSERT INTO tokens(machine_id, empreinte, cree_le, remplace_id) VALUES (?, ?, ?, ?)`,
		machine, e[:], maintenant.Unix(), id); err != nil {
		return "", err
	}
	var nom string
	_ = tx.QueryRowContext(ctx, `SELECT nom FROM machines WHERE id = ?`, machine).Scan(&nom)
	if err := audit(ctx, tx, maintenant.Unix(), "agent", "token_renouvele", nom, "", "***", adresse); err != nil {
		return "", err
	}
	return token, tx.Commit()
}

func (f *Flotte) renouvelerToken(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	actuel, _ := ingestion.TokenRequete(r) // déjà vérifié par l'accueil
	adresse := web.AdresseClient(r).String()
	token, err := RenouvelerToken(r.Context(), f.opt.DB, m.ID, ingestion.Empreinte(actuel), adresse, f.opt.Maintenant())
	switch {
	case errors.Is(err, ErrDejaRemplace):
		f.opt.Journal.Warn("ancien token encore utilisé alors que son remplaçant sert déjà : token peut-être copié ; en cas de doute, révoquer et remettre un token", "machine", m.Nom, "ip", adresse)
		f.opt.Ingestion.NoterRefus(m, "ancien token utilisé alors que le nouveau sert déjà (copié ?)", adresse)
		w.WriteHeader(http.StatusNoContent)
	case err != nil:
		f.opt.Journal.Error("renouvellement du token", "machine", m.Nom, "erreur", err)
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
	case token == "":
		w.WriteHeader(http.StatusNoContent)
	default:
		f.opt.Journal.Info("token renouvelé, remis à l'agent", "machine", m.Nom)
		w.Header().Set("Cache-Control", "no-store")
		repondreJSON(w, http.StatusOK, protocole.ReponseToken{Token: token})
	}
}
