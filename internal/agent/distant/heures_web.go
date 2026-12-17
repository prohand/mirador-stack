// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"mirador-stack/internal/protocole"
)

// maxHeuresWebEnvoi : envois au plus après un même battement (une heure
// de 50 sites = 5 envois ; le reste attend le battement suivant).
const maxHeuresWebEnvoi = 6

// envoyerHeuresWeb : après un battement réussi, les classements des heures
// finies du trafic web (SPEC § 219, lot 3) partent au serveur, dans
// l'ordre, puis sont oubliés. Revue du 16/12, SPEC § 230.3 : chaque envoi
// est acquitté par lui-même (identité), plus par sa position dans la file,
// qui peut changer pendant l'envoi (heure finie, plus vieille poussée).
//   - 204 : reçus ;
//   - 404 : serveur trop ancien : plus d'envoi jusqu'au prochain démarrage,
//     la file est vidée ;
//   - 400, 413 : refusés (heure très fausse…) : cet envoi est oublié ;
//   - autre (panne, limite) : nouvel essai au battement suivant.
func (l *Lien) envoyerHeuresWeb(ctx context.Context) {
	if l.HeuresWeb == nil || l.HeuresWebRecues == nil || l.sansHeuresWeb.Load() {
		return
	}
	liste := l.HeuresWeb()
	for i, h := range liste {
		if i >= maxHeuresWebEnvoi {
			return
		}
		corps, err := json.Marshal(h)
		if err != nil || len(corps) > protocole.TailleHeureWeb {
			l.HeuresWebRecues(liste[i : i+1]) // ne passera jamais : oublié
			continue
		}
		ctxR, annuler := context.WithTimeout(ctx, 10*time.Second)
		resp, _, err := l.requete(ctxR, http.MethodPost, protocole.CheminTraficWebHeure, corps,
			map[string]string{"Content-Type": "application/json"}, 1<<10)
		annuler()
		switch {
		case err != nil:
			l.Journal.Debug("trafic web : classements non envoyés", "erreur", err)
			return
		case resp.StatusCode == http.StatusNoContent:
			l.HeuresWebRecues(liste[i : i+1])
		case resp.StatusCode == http.StatusNotFound:
			l.sansHeuresWeb.Store(true)
			l.HeuresWebRecues(liste[i:])
			return
		case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusRequestEntityTooLarge:
			l.Journal.Warn("trafic web : classements refusés par le serveur", "heure", time.Unix(h.Heure, 0).Format(time.DateTime))
			l.HeuresWebRecues(liste[i : i+1])
		default:
			l.Journal.Debug("trafic web : classements non envoyés", "statut", resp.StatusCode)
			return
		}
	}
}
