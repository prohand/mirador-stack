// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"mirador-stack/internal/protocole"
)

// questionErreursWeb : réglage coupé : le serveur est interrogé (envoi
// vide) toutes les 10 min.
const questionErreursWeb = 10 * time.Minute

// envoyerErreursWeb : après un battement réussi (SPEC § 219.17).
//   - réglage connu « oui » : les 5xx vues depuis l'envoi d'avant partent ;
//   - sinon : un envoi vide toutes les 10 min, pour savoir si le réglage a
//     été coché (rien n'est gardé en mémoire avant) ;
//   - 204 : l'en-tête EnteteWebErreurs donne le réglage ;
//   - 404 : serveur trop ancien : plus d'envoi jusqu'au prochain démarrage ;
//   - panne : les lignes sont perdues (comme le direct), nouvel essai au
//     battement suivant.
func (l *Lien) envoyerErreursWeb(ctx context.Context) {
	if l.ErreursWeb == nil || l.GarderErreursWeb == nil || l.sansErreursWeb.Load() {
		return
	}
	maintenant := time.Now()
	question := maintenant.Unix() >= l.questionErreurs.Load()
	var e protocole.TraficWebErreurs
	if l.erreursWeb.Load() {
		e = l.ErreursWeb()
	}
	if len(e.Lignes) == 0 && e.Perdues == 0 && !question {
		return
	}
	if e.Lignes == nil {
		e.Lignes = []protocole.DirectLigne{}
	}
	if !l.webOrigine.Load() {
		protocole.SansOrigine(e.Lignes)
	}
	corps, err := json.Marshal(e)
	if err != nil || len(corps) > protocole.TailleErreursWeb {
		return
	}
	ctxR, annuler := context.WithTimeout(ctx, 10*time.Second)
	resp, _, err := l.requete(ctxR, http.MethodPost, protocole.CheminTraficWebErreurs, corps,
		map[string]string{"Content-Type": "application/json"}, 1<<10)
	annuler()
	switch {
	case err != nil:
		l.Journal.Debug("trafic web : erreurs 5xx non envoyées", "erreur", err)
	case resp.StatusCode == http.StatusNotFound:
		l.sansErreursWeb.Store(true)
		l.erreursWeb.Store(false)
		l.GarderErreursWeb(false)
	case resp.StatusCode == http.StatusNoContent:
		// Toujours redit au lecteur : il a pu être refait (nouvelle
		// configuration) et ne plus rien garder.
		oui := resp.Header.Get(protocole.EnteteWebErreurs) == "1"
		l.webOrigine.Store(resp.Header.Get(protocole.EnteteWebOrigine) == "1")
		l.erreursWeb.Store(oui)
		l.GarderErreursWeb(oui)
		l.questionErreurs.Store(maintenant.Add(questionErreursWeb).Unix())
	default:
		l.webOrigine.Store(false) // serveur remis à une ancienne version : il refuse ces champs
		l.Journal.Debug("trafic web : erreurs 5xx refusées", "statut", resp.StatusCode)
		l.questionErreurs.Store(maintenant.Add(questionErreursWeb).Unix())
	}
}
