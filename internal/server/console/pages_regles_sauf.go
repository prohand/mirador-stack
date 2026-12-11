// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"mirador-stack/internal/server/alertes"
)

// Machines exclues d'une règle (« sauf pour », SPEC § 202) : une page par
// règle, ouverte depuis la liste des règles, la page de la règle ou la
// fiche d'une alerte (« Ne plus alerter pour cette machine »). Vaut aussi
// pour les règles gérées par un modèle.

// choixSauf : une case de la page (machine du parc, machine en alerte pour
// la règle ou nom déjà exclu).
type choixSauf struct {
	Nom      string
	Coche    bool
	EnAlerte bool
	Inconnue bool // pas une machine du parc (sonde, équipement, ancien nom)
}

type donneesSauf struct {
	Nom    string
	Choix  []choixSauf
	Exclus []string
	Modele string // titre du modèle qui gère la règle, vide sinon
}

func (c *Console) pageSaufRegle(q *req) {
	nom := q.r.PathValue("nom")
	r, ok := c.trouverRegle(q, nom)
	if !ok {
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Règle introuvable", "regles", nil)
		return
	}
	sauf, err := alertes.LireSauf(q.r.Context(), c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	d := donneesSauf{Nom: r.Nom, Exclus: sauf[r.Nom]}
	if m, _ := modeleDeRegle(r); m != nil {
		d.Modele = m.Titre
	}
	// Cases : machines du parc, puis celles en alerte pour la règle, puis
	// les noms exclus qui ne sont ni l'un ni l'autre. Lien « ajouter » de
	// la fiche d'une alerte : la case arrive cochée (rien n'est enregistré
	// avant le bouton).
	ajouter := strings.TrimSpace(q.r.URL.Query().Get("ajouter"))
	vus := map[string]int{}
	ajout := func(n string, inconnue bool) *choixSauf {
		if i, ok := vus[n]; ok {
			return &d.Choix[i]
		}
		vus[n] = len(d.Choix)
		d.Choix = append(d.Choix, choixSauf{Nom: n, Inconnue: inconnue, Coche: slices.Contains(d.Exclus, n) || n == ajouter})
		return &d.Choix[len(d.Choix)-1]
	}
	ms, _ := c.machines(q.r.Context())
	for _, m := range ms {
		if m.Statut == "approuvee" {
			ajout(m.Nom, false)
		}
	}
	if c.opt.Alertes != nil {
		for _, a := range c.opt.Alertes.EnCours() {
			if inst := a.Etiquettes.Get("instance"); a.Regle == r.Nom && inst != "" {
				ajout(inst, true).EnAlerte = true
			}
		}
	}
	for _, n := range d.Exclus {
		ajout(n, true)
	}
	if ajouter != "" {
		if _, err := alertes.NettoyerSauf([]string{ajouter}); err == nil {
			ajout(ajouter, true)
		}
	}
	slices.SortFunc(d.Choix, func(a, b choixSauf) int { return strings.Compare(strings.ToLower(a.Nom), strings.ToLower(b.Nom)) })
	c.rendre(q, "regle-sauf", q.Tf("Machines exclues : %s", q.T(libelleRegle(r.Nom))), "regles", d)
}

// postSaufRegle : enregistre la liste (cases cochées + « autres noms »).
// Exclure une machine fait taire ses alertes : code 2FA ou mode
// administration, comme pour changer la règle.
func (c *Console) postSaufRegle(q *req) {
	nom := q.r.PostFormValue("nom")
	retour := "/rules/except/" + url.PathEscape(nom)
	r, ok := c.trouverRegle(q, nom)
	if !ok {
		c.retour(q, "/rules", fmt.Errorf("règle %s inconnue", nom), "")
		return
	}
	if err := c.verifierCode(q); err != nil {
		c.retour(q, retour, err, "")
		return
	}
	noms := q.r.PostForm["machine"]
	noms = append(noms, strings.FieldsFunc(q.r.PostFormValue("autres"), func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';'
	})...)
	noms, err := alertes.NettoyerSauf(noms)
	if err == nil {
		err = alertes.ReglerSauf(q.r.Context(), c.db, r.Nom, noms, q.qui(), q.t)
	}
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	// Le moteur relit la liste tout de suite (sinon : au prochain tour).
	if c.opt.Alertes != nil {
		_ = c.opt.Alertes.Recharger(q.r.Context())
	}
	// Message en français : flash le traduit (SPEC § 159).
	ok2 := fmt.Sprintf("%s : plus aucune machine exclue", r.Nom)
	if len(noms) > 0 {
		ok2 = fmt.Sprintf("%s : %d machine(s) exclue(s)", r.Nom, len(noms))
	}
	c.retour(q, "/rules?q="+url.QueryEscape(r.Nom), nil, ok2)
}

// trouverRegle : la règle de ce nom (faux si elle n'existe pas).
func (c *Console) trouverRegle(q *req, nom string) (alertes.Regle, bool) {
	rs, err := alertes.ListerRegles(q.r.Context(), c.db)
	if err != nil {
		return alertes.Regle{}, false
	}
	for _, r := range rs {
		if r.Nom == nom {
			return r, true
		}
	}
	return alertes.Regle{}, false
}
