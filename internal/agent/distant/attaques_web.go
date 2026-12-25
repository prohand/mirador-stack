// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"mirador-stack/internal/protocole"
)

// envoyerAttaquesWeb : requêtes d'attaque vues par le trafic web (SPEC
// § 355), après un battement réussi. Même échange que les 5xx gardées 24 h
// (erreurs_web.go) : le serveur dit s'il les veut.
func (l *Lien) envoyerAttaquesWeb(ctx context.Context) {
	if l.AttaquesWeb == nil || l.GarderAttaquesWeb == nil || l.sansAttaquesWeb.Load() {
		return
	}
	maintenant := time.Now()
	question := maintenant.Unix() >= l.questionAttaques.Load()
	var e protocole.AttaquesWeb
	if l.attaquesWeb.Load() {
		e = l.AttaquesWeb()
	}
	if len(e.Lignes) == 0 && !question {
		return
	}
	if e.Lignes == nil {
		e.Lignes = []protocole.AttaqueWeb{}
	}
	corps, err := json.Marshal(e)
	if err != nil || len(corps) > protocole.TailleAttaquesWeb {
		return
	}
	ctxR, annuler := context.WithTimeout(ctx, 10*time.Second)
	resp, _, err := l.requete(ctxR, http.MethodPost, protocole.CheminAttaquesWeb, corps,
		map[string]string{"Content-Type": "application/json"}, 1<<10)
	annuler()
	switch {
	case err != nil:
		l.Journal.Debug("trafic web : attaques non envoyées", "erreur", err)
	case resp.StatusCode == http.StatusNotFound: // serveur trop ancien
		l.sansAttaquesWeb.Store(true)
		l.attaquesWeb.Store(false)
		l.GarderAttaquesWeb(false)
	case resp.StatusCode == http.StatusNoContent:
		oui := resp.Header.Get(protocole.EnteteAttaquesWeb) == "1"
		l.attaquesWeb.Store(oui)
		l.GarderAttaquesWeb(oui)
		l.questionAttaques.Store(maintenant.Add(questionErreursWeb).Unix())
	default:
		l.Journal.Debug("trafic web : attaques refusées", "statut", resp.StatusCode)
		l.questionAttaques.Store(maintenant.Add(questionErreursWeb).Unix())
	}
}
