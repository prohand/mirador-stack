// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Page « Ajouter une sonde » (SPEC § 264, retour du 21/12 : « Ajouter une
// sonde et ajouter une machine doivent se ressembler »). Même plan que
// /machines/add : étapes en haut, « 1. Quoi ? » en cartes, « 2. Réglages »
// avec les champs utiles seulement, options repliées.

// typesAjoutSonde : choix de la carte « Quoi ? » (liste fermée).
var typesAjoutSonde = map[string]bool{"machine": true, essais.HTTP: true, essais.TCP: true, essais.Ping: true, essais.DNS: true}

type donneesAjoutSonde struct {
	Quoi     string       // machine, http, tcp, ping, dns
	Nouvelle essais.Sonde // saisie (vide, ou gardée après un refus)
	Depuis   []string     // serveur + collecteurs
	Toutes   []string     // machines (« Machine liée »)
	Ajout    ajoutSonde   // « Depuis une machine »
}

// pageAjoutSonde : quoi vide → « Depuis une machine » s'il y a des
// machines avec agent, sinon « Page web ». s : saisie à réafficher.
func (c *Console) pageAjoutSonde(q *req, quoi string, s essais.Sonde) {
	ctx := q.r.Context()
	d := donneesAjoutSonde{Nouvelle: s, Depuis: []string{essais.ServeurLocal}, Toutes: c.nomsMachines(ctx)}
	if cs, err := flotte.Collecteurs(ctx, c.db); err == nil {
		d.Depuis = append(d.Depuis, cs...)
	}
	choisie := q.r.URL.Query().Get("ajouter")
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			if m.Type != "agent" || m.Statut != "approuvee" {
				continue
			}
			d.Ajout.Machines = append(d.Ajout.Machines, m.Nom)
			if m.Nom == choisie {
				d.Ajout.Choisie = m.Nom
				_, releveur, _ := flotte.CollecteurDe(ctx, c.db, m.ID)
				d.Ajout.Bloc = c.sondesMachineL(ctx, m, releveur, q.t, q.l)
			}
		}
	}
	switch {
	case typesAjoutSonde[quoi]:
		d.Quoi = quoi
	case choisie != "" || len(d.Ajout.Machines) > 0:
		d.Quoi = "machine"
	default:
		d.Quoi = essais.HTTP
	}
	if d.Quoi != "machine" {
		d.Nouvelle.Type = d.Quoi
	}
	c.rendre(q, "sondes-ajouter", "Ajouter une sonde", "sondes", d)
}
