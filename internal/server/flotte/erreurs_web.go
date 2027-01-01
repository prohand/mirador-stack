// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/traficweb"
)

// recevoirErreursWeb : réponses 5xx d'une machine (SPEC § 219.17), ou
// simple question (corps vide) ; la réponse dit toujours si le serveur les
// garde (en-tête EnteteWebErreurs), et l'agent n'en garde aucune sinon.
//  1. accueil commun des agents (places, débits, token) ;
//  2. corps borné (128 Kio), JSON, Valider() (codes 500 à 599, textes
//     nettoyés) ;
//  3. réglage coupé, module coupé, machine exclue ou détail coupé : « 0 »,
//     rien n'est gardé ;
//  4. heures ramenées à l'horloge du serveur ; plus vieilles que 24 h ou
//     dans le futur : ignorées ;
//  5. adresses retirées si le réglage « Adresses des clients » est
//     « aucune » (changé depuis l'envoi).
//
// Rien du contenu (chemins, adresses) n'est écrit dans le journal.
func (f *Flotte) recevoirErreursWeb(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	var e protocole.TraficWebErreurs
	if err := lireJSONTaille(r, &e, protocole.TailleErreursWeb); err != nil {
		erreur(w, http.StatusBadRequest, "erreurs illisibles")
		return
	}
	if err := e.Valider(); err != nil {
		erreur(w, http.StatusBadRequest, "erreurs invalides")
		return
	}
	w.Header().Set(protocole.EnteteWebOrigine, "1") // SPEC § 599
	ctx := r.Context()
	reg, err := traficweb.Lire(ctx, f.opt.DB)
	if err != nil {
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	if !reg.Erreurs24h || reg.SansDetail || reg.Exclue(m.ID) || !traficweb.ModuleActif(ctx, f.opt.DB) {
		w.Header().Set(protocole.EnteteWebErreurs, "0")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	maintenant := f.opt.Maintenant()
	var ecart int64 // ms à retirer à l'heure de l'agent
	if d, ok := f.opt.Ingestion.Decalage(m.ID); ok && (d > toleranceHeureAgent || d < -toleranceHeureAgent) {
		ecart = d.Milliseconds()
	}
	debut, fin := maintenant.Add(-traficweb.GardeErreurs).UnixMilli(), maintenant.Add(5*time.Minute).UnixMilli()
	lignes := e.Lignes[:0]
	for _, l := range e.Lignes {
		l.T -= ecart
		if l.T < debut || l.T > fin {
			continue
		}
		l.Client = traficweb.ClientSelon(reg.Adresses, l.Client) // SPEC § 230.2
		lignes = append(lignes, l)
	}
	if len(lignes) > 0 || e.Perdues > 0 {
		if err := traficweb.EnregistrerErreurs(ctx, f.opt.DB, m.ID, lignes, e.Perdues, maintenant); err != nil {
			f.opt.Journal.Error("trafic web : erreurs 5xx non rangées", "machine", m.Nom, "erreur", err)
			erreur(w, http.StatusServiceUnavailable, "base indisponible")
			return
		}
	}
	w.Header().Set(protocole.EnteteWebErreurs, "1")
	w.WriteHeader(http.StatusNoContent)
}
