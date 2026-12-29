// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io"
	"net/http"
	"time"

	"mirador-stack/internal/server/annonces"
)

// Pages à jour au moment du changement (SPEC § 524). Chaque onglet visible
// garde un flux ouvert : le serveur y écrit seulement « alertes », « sondes »…
// La page redemande alors les blocs concernés (data-vivant), avec ses droits
// habituels (js/03-auto-refresh.js). Rien ici ne lit une base.

const (
	// cheminVivant : pas une activité, la session finit à l'heure (protegerP).
	cheminVivant = "/changes"
	// enteteFond : page redemandée par le script. Ni activité de la session, ni
	// message « enregistré » consommé à la place de la vraie page.
	enteteFond = "X-Mirador-Fond"

	maxFluxVivant   = 64 // onglets, pour tous les comptes (environ 4 Mo)
	dureeFluxVivant = 30 * time.Minute
	// rythmeVivant : écart au moins entre deux annonces à une page ; une
	// panne de tout le parc ne fait pas recharger en boucle.
	rythmeVivant = 2 * time.Second
)

// deFond : demandé par le script, pas par la personne.
func deFond(r *http.Request) bool {
	return r.URL.Path == cheminVivant || (r.Method == http.MethodGet && r.Header.Get(enteteFond) != "")
}

func (c *Console) fluxVivant(q *req) {
	if c.opt.Annonces == nil {
		http.Error(q.w, q.T("indisponible"), http.StatusNotFound)
		return
	}
	// ?pour=crowdsec : page ouverte, CrowdSec est lu toutes les 15 s au lieu
	// d'une minute (SPEC § 525), tant que le flux tient.
	regarder := func() {}
	if q.r.URL.Query().Get("pour") == "crowdsec" && perimetreDe(q.r.Context()) == nil && c.crowdsecActif() {
		regarder = func() { c.opt.Crowdsec.Regarder(time.Now()) }
	}
	liberer, ok := placeFlux(q, c.placesVivant)
	if !ok {
		return
	}
	defer liberer()
	if c.nbVivant.Add(1) > maxFluxVivant {
		c.nbVivant.Add(-1)
		http.Error(q.w, q.T("trop de pages en direct"), http.StatusTooManyRequests)
		return
	}
	defer c.nbVivant.Add(-1)
	var voit func(string) bool
	if p := perimetreDe(q.r.Context()); p != nil {
		voit = p.voit
	}
	a := c.opt.Annonces.Abonner(voit)
	defer c.opt.Annonces.Quitter(a)
	h := q.w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(q.w)
	ecrire := func(s string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(delaiEcritFlux))
		if _, err := io.WriteString(q.w, s); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	q.w.WriteHeader(http.StatusOK)
	if !ecrire("event: ouvert\ndata: \n\n") {
		return
	}
	regarder()
	fin := time.NewTimer(dureeFluxVivant)
	defer fin.Stop()
	bat := time.NewTicker(battementFlux)
	defer bat.Stop()
	valable := c.gardeFlux(q)
	for {
		if !valable() {
			ecrire("event: fin\ndata: session\n\n")
			return
		}
		select {
		case <-q.r.Context().Done():
			return
		case <-fin.C:
			return // la page rouvre le flux
		case <-bat.C:
			regarder()
			if !ecrire(": \n\n") {
				return
			}
		case <-a.C:
			if s := c.opt.Annonces.Prendre(a); s != 0 && !ecrire("event: change\ndata: "+s.String()+"\n\n") {
				return
			}
			select {
			case <-q.r.Context().Done():
				return
			case <-time.After(rythmeVivant):
			}
		}
	}
}

// annoncerAction : une action vient d'être faite dans l'interface (acquitter,
// approuver, modifier une sonde…) : les autres pages ouvertes la montrent.
func (c *Console) annoncerAction(r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		c.opt.Annonces.Dire(annonces.Tout, "")
	}
}
