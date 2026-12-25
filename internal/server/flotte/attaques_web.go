// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/traficweb"
)

// recevoirAttaquesWeb : requêtes d'attaque d'une machine (SPEC § 355), ou
// simple question (corps vide). Mêmes contrôles que recevoirErreursWeb :
// token, débit, corps borné, valeurs vérifiées, réglages du module relus.
// L'heure notée est celle du serveur.
func (f *Flotte) recevoirAttaquesWeb(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	var e protocole.AttaquesWeb
	if err := lireJSONTaille(r, &e, protocole.TailleAttaquesWeb); err != nil {
		erreur(w, http.StatusBadRequest, "attaques illisibles")
		return
	}
	if err := e.Valider(); err != nil {
		erreur(w, http.StatusBadRequest, "attaques invalides")
		return
	}
	reg, err := traficweb.Lire(r.Context(), f.opt.DB)
	if err != nil {
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	if f.opt.ApresAttaquesWeb == nil || reg.SansDetail || reg.Exclue(m.ID) || !traficweb.ModuleActif(r.Context(), f.opt.DB) {
		w.Header().Set(protocole.EnteteAttaquesWeb, "0")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for i := range e.Lignes {
		e.Lignes[i].Client = traficweb.ClientSelon(reg.Adresses, e.Lignes[i].Client)
	}
	f.opt.ApresAttaquesWeb(m.Nom, e.Lignes, f.opt.Maintenant())
	w.Header().Set(protocole.EnteteAttaquesWeb, "1")
	w.WriteHeader(http.StatusNoContent)
}
