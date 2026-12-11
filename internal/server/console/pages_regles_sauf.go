// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"mirador-stack/internal/server/alertes"
)

// Machines exclues d'une règle (« sauf pour », SPEC § 202) : une page par
// règle, ouverte depuis la liste des règles, la page de la règle ou la
// fiche d'une alerte (« Ne plus alerter pour cette machine »). Vaut aussi
// pour les règles gérées par un modèle.

// Page pensée pour un grand parc (retour du 12/12 : « avec un grand parc
// ce n'est pas pratique de cocher ») : pas une case par machine du parc.
// Cases seulement pour les machines déjà exclues (décocher = retirer) et
// celles en alerte pour la règle (cocher = exclure) ; les autres
// s'ajoutent dans un champ avec suggestions (liste des machines du parc).

// choixSauf : une case de la page.
type choixSauf struct {
	Nom      string
	Coche    bool // déjà exclue
	EnAlerte bool
	HorsParc bool // pas une machine du parc (sonde, équipement, ancien nom)
}

type donneesSauf struct {
	Nom     string
	Choix   []choixSauf
	Exclus  []string
	Parc    []string // suggestions du champ « Ajouter »
	Ajouter string   // prérempli (lien de la fiche d'une alerte)
	Modele  string   // titre du modèle qui gère la règle, vide sinon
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
	parc := map[string]bool{}
	ms, _ := c.machines(q.r.Context())
	for _, m := range ms {
		if m.Statut == "approuvee" {
			parc[m.Nom] = true
			if !slices.Contains(d.Exclus, m.Nom) {
				d.Parc = append(d.Parc, m.Nom)
			}
		}
	}
	slices.Sort(d.Parc)
	for _, n := range d.Exclus {
		d.Choix = append(d.Choix, choixSauf{Nom: n, Coche: true, HorsParc: !parc[n]})
	}
	// Machines en alerte pour la règle (non exclues), après les exclues.
	var enAlerte []choixSauf
	if c.opt.Alertes != nil {
		for _, a := range c.opt.Alertes.EnCours() {
			inst := a.Etiquettes.Get("instance")
			if a.Regle != r.Nom || inst == "" || slices.Contains(d.Exclus, inst) || slices.ContainsFunc(enAlerte, func(x choixSauf) bool { return x.Nom == inst }) {
				continue
			}
			enAlerte = append(enAlerte, choixSauf{Nom: inst, EnAlerte: true, HorsParc: !parc[inst]})
		}
	}
	slices.SortFunc(enAlerte, func(a, b choixSauf) int { return strings.Compare(strings.ToLower(a.Nom), strings.ToLower(b.Nom)) })
	d.Choix = append(d.Choix, enAlerte...)
	// Lien « ajouter » de la fiche d'une alerte : champ prérempli (rien
	// n'est enregistré avant le bouton).
	if v := strings.TrimSpace(q.r.URL.Query().Get("ajouter")); v != "" && !slices.Contains(d.Exclus, v) {
		if _, err := alertes.NettoyerSauf([]string{v}); err == nil {
			d.Ajouter = v
		}
	}
	c.rendre(q, "regle-sauf", q.Tf("Machines exclues : %s", q.T(libelleRegle(r.Nom))), "regles", d)
}

// postSaufRegle : enregistre la liste (cases cochées + champ « Ajouter »).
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
		return r == ',' || r == ';' || unicode.IsSpace(r) // un nom n'a jamais d'espace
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
