// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"net/netip"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/traficweb"
)

// recevoirHeuresWeb : classements d'une heure finie du trafic web (SPEC
// § 219, lot 3), dans l'ordre :
//  1. accueil commun des agents (places, débits, token) ;
//  2. corps borné (128 Kio), JSON, Valider() (bornes, textes nettoyés,
//     clients = adresses) ;
//  3. heure ramenée à l'horloge du serveur, finie, de moins de 26 h ;
//  4. module coupé, machine exclue ou détail coupé : rien n'est gardé
//     (204 : l'agent oublie) ;
//  5. pays calculés (GeoIP active), puis écriture.
//
// Rien du contenu (chemins, adresses) n'est écrit dans le journal.
func (f *Flotte) recevoirHeuresWeb(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	var h protocole.TraficWebHeure
	if err := lireJSONTaille(r, &h, protocole.TailleHeureWeb); err != nil {
		erreur(w, http.StatusBadRequest, "classements illisibles")
		return
	}
	if err := h.Valider(); err != nil {
		erreur(w, http.StatusBadRequest, "classements invalides")
		return
	}
	maintenant := f.opt.Maintenant()
	// Horloge de l'agent décalée : heure du serveur, arrondie à l'heure
	// la plus proche (l'agent change d'heure à sa propre horloge).
	if d, ok := f.opt.Ingestion.Decalage(m.ID); ok && (d > toleranceHeureAgent || d < -toleranceHeureAgent) {
		t := h.Heure - int64(d/time.Second)
		h.Heure = (t + 1800) / 3600 * 3600
	}
	if err := traficweb.VerifierHeure(h.Heure, maintenant); err != nil {
		erreur(w, http.StatusBadRequest, "heure pas finie ou trop vieille")
		return
	}
	ctx := r.Context()
	reg, err := traficweb.Lire(ctx, f.opt.DB)
	if err != nil {
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	if !traficweb.ModuleActif(ctx, f.opt.DB) || reg.Exclue(m.ID) || reg.SansDetail {
		w.WriteHeader(http.StatusNoContent) // rien n'est gardé
		return
	}
	if reg.Adresses == traficweb.AdressesAucune {
		for i := range h.Sites {
			h.Sites[i].PaysSeulement = true // réglage changé depuis l'envoi : rien n'est gardé
		}
	} else if reg.Adresses == traficweb.AdressesMasquees {
		// Agent pas encore à jour du réglage : masquées ici (SPEC § 230.2).
		for i := range h.Sites {
			h.Sites[i].Clients = traficweb.ComptesSelon(reg.Adresses, h.Sites[i].Clients)
		}
	}
	var pays func(netip.Addr) string
	if f.opt.Pays != nil {
		pays = f.opt.Pays()
	}
	var loc *time.Location // nil : fuseau de la machine du serveur
	if f.opt.Fuseau != nil {
		loc = f.opt.Fuseau()
	}
	if err := traficweb.EnregistrerHeure(ctx, f.opt.DB, m.ID, &h, pays, loc); err != nil {
		f.opt.Journal.Error("trafic web : classements non rangés", "machine", m.Nom, "erreur", err)
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
