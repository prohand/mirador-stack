// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"mirador-stack/internal/protocole"
)

// envoyerCoupures : après un battement réussi, les coupures d'envoi finies
// (SPEC § 195) partent au serveur, puis sont oubliées (celles envoyées,
// par identité : revue du 16/12, SPEC § 230.3).
//   - 204 : reçues ;
//   - 404 : serveur d'avant le § 195 : plus d'envoi jusqu'au prochain
//     démarrage (les coupures sont oubliées, elles ne serviraient à rien) ;
//   - 400 : refusées (heure de l'agent très fausse…) : oubliées aussi ;
//   - autre (panne, limite) : nouvel essai au battement suivant.
func (l *Lien) envoyerCoupures(ctx context.Context) {
	if l.Coupures == nil || l.sansCoupures.Load() {
		return
	}
	liste := l.Coupures.Finies()
	if len(liste) == 0 {
		return
	}
	corps, err := json.Marshal(protocole.Coupures{Coupures: liste})
	if err != nil {
		return
	}
	ctx, annuler := context.WithTimeout(ctx, 10*time.Second)
	defer annuler()
	resp, _, err := l.requete(ctx, http.MethodPost, protocole.CheminCoupures, corps,
		map[string]string{"Content-Type": "application/json"}, 1<<10)
	switch {
	case err != nil:
		l.Journal.Debug("coupures non envoyées", "erreur", err)
	case resp.StatusCode == http.StatusNoContent:
		l.Coupures.Recues(liste)
	case resp.StatusCode == http.StatusNotFound:
		l.sansCoupures.Store(true)
		l.Coupures.Recues(liste)
	case resp.StatusCode == http.StatusBadRequest:
		l.Journal.Warn("coupures refusées par le serveur", "nombre", len(liste))
		l.Coupures.Recues(liste)
	default:
		l.Journal.Debug("coupures non envoyées", "statut", resp.StatusCode)
	}
}
