// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/url"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
)

// « Régler » sur la page d'une alerte (SPEC § 585) : changer son seuil sans
// chercher la règle, pour la machine, son groupe ou tout le parc.

// reglageAlerte : le menu « Régler ». Param vide : la règle n'a pas de seuil
// à changer ici (règle libre, ou modèle sans seuil), le bouton ouvre la règle.
type reglageAlerte struct {
	Param   *modeles.Parametre
	Modele  string
	Machine string
	ID      int64
	Groupe  string
	Valeur  float64
	Origine string // d'où vient la valeur d'aujourd'hui (modeles.SeuilDe)
	Etendue modeles.Etendue
	Lien    string // la règle, ou le modèle qui la gère
	// Fournie : règle de Mirador sans modèle (SPEC § 591). Son seuil est dans
	// la règle : il vaut pour tout le parc, sans choix « pour qui ».
	Fournie bool
	Dessous bool // Fournie : l'alerte part en dessous du seuil
}

// PourQui : choix coché au départ, là où la valeur est réglée aujourd'hui.
func (r reglageAlerte) PourQui() string {
	if r.Origine == "" {
		return "machine"
	}
	return r.Origine
}

// Phrase : d'où vient la valeur d'aujourd'hui.
func (r reglageAlerte) Phrase() string { return phraseOrigine[r.Origine] }

var phraseOrigine = map[string]string{"": "la valeur d'origine", "machine": "réglé pour cette machine", "groupe": "réglé pour le groupe", "parc": "réglé pour tout le parc"}

// reglageDeAlerte prépare le menu.
func (c *Console) reglageDeAlerte(ctx context.Context, a *alertes.Alerte, r alertes.Regle) *reglageAlerte {
	g := &reglageAlerte{Lien: "/rules/edit/" + url.PathEscape(r.Nom)}
	mod, lien := modeleDeRegle(r)
	if mod == nil {
		if s, ok := alertes.SeuilDeRegle(r); ok {
			g.Fournie, g.Dessous, g.Machine, g.Valeur = true, s.Dessous, a.Etiquettes.Get("instance"), s.Valeur
			g.Param = &modeles.Parametre{Titre: s.Titre, Unite: s.Unite, Defaut: s.Defaut, Min: s.Min, Max: s.Max}
			if s.Valeur != s.Defaut {
				g.Origine = "parc"
			}
		}
		return g
	}
	g.Lien = lien
	nom := a.Etiquettes.Get("instance")
	ps := mod.ParametresRegle(r.Nom)
	if nom == "" || len(ps) != 1 {
		return g
	}
	ms, err := c.machines(ctx)
	if err != nil {
		return g
	}
	for _, m := range ms {
		if m.Nom != nom {
			continue
		}
		v, origine, ok, err := modeles.SeuilDe(ctx, c.db, mod.Nom, ps[0].Nom, m.ID, m.Groupe)
		if err != nil || !ok {
			return g
		}
		g.Param, g.Modele, g.Machine, g.ID, g.Groupe, g.Valeur, g.Origine = &ps[0], mod.Nom, m.Nom, m.ID, m.Groupe, v, origine
		if g.Etendue, err = modeles.EtendueSeuil(ctx, c.db, mod.Nom, ps[0].Nom, m.ID, m.Groupe); err != nil {
			c.journal.Warn("machines touchées par un seuil non comptées", "erreur", err)
		}
	}
	return g
}

// reglerAlerte : envoi du menu. Le seuil, la règle et la machine viennent de
// l'alerte ; le formulaire ne donne que la valeur et pour qui.
func (c *Console) reglerAlerte(q *req, id int64) (string, error) {
	ctx := q.r.Context()
	if err := c.verifierCode(q); err != nil {
		return "", err
	}
	a, err := alertes.LireAlerte(ctx, c.db, id)
	if err != nil {
		return "", err
	}
	r, ok := c.trouverRegle(q, a.Regle)
	if !ok {
		return "", errors.New("cette règle n'existe plus")
	}
	g := c.reglageDeAlerte(ctx, &a, r)
	if g.Param == nil {
		return "", errors.New("cette alerte n'a pas de seuil à régler ici")
	}
	if g.Fournie {
		return c.reglerFournie(q, r, g)
	}
	// Portées à changer : celle choisie, puis les plus précises de cette
	// machine, retirées, sinon son réglage à elle cacherait le nouveau.
	portees := []string{modeles.PorteeMachine(g.ID)}
	switch pour := q.r.PostFormValue("pour_qui"); pour {
	case "machine":
	case "groupe", "parc":
		if g.Groupe != "" {
			portees = append([]string{modeles.PorteeGroupe(g.Groupe)}, portees...)
		} else if pour == "groupe" {
			return "", errors.New("cette machine n'a pas de groupe")
		}
		if pour == "parc" {
			portees = append([]string{modeles.PorteeParc}, portees...)
		}
	default:
		return "", errors.New("choisir pour qui régler le seuil")
	}
	var v *float64 // nil : retour à la valeur d'origine
	if q.r.PostFormValue("origine") == "" {
		x, err := modeles.Trouver(g.Modele).LireValeur(g.Param.Nom, q.r.PostFormValue("seuil"))
		if err != nil {
			return "", err
		}
		v = &x
	}
	for i, p := range portees {
		if i > 0 {
			v = nil
		}
		if err := modeles.ReglerSeuil(ctx, c.db, p, g.Modele, g.Param.Nom, v, q.qui(), q.t); err != nil {
			return "", err
		}
	}
	x, origine, _, err := modeles.SeuilDe(ctx, c.db, g.Modele, g.Param.Nom, g.ID, g.Groupe)
	if err != nil {
		return "", err
	}
	return q.Tf("seuil de %s : %s, %s (pris en compte sous une minute)", g.Machine, valeurUnite(q.l, x, g.Param.Unite), q.T(phraseOrigine[origine])), nil
}

// reglerFournie : le seuil d'une règle de Mirador, changé dans la règle.
func (c *Console) reglerFournie(q *req, r alertes.Regle, g *reglageAlerte) (string, error) {
	v := g.Param.Defaut
	if q.r.PostFormValue("origine") == "" {
		var err error
		if v, err = (&modeles.Modele{Parametres: []modeles.Parametre{*g.Param}}).LireValeur("", q.r.PostFormValue("seuil")); err != nil {
			return "", err
		}
	}
	r, err := alertes.AvecSeuil(r, v)
	if err != nil {
		return "", err
	}
	if _, err := alertes.Enregistrer(q.r.Context(), c.db, []alertes.Regle{r}, q.qui(), q.t); err != nil {
		return "", err
	}
	origine := "parc"
	if v == g.Param.Defaut {
		origine = ""
	}
	return q.Tf("seuil : %s, %s (pris en compte sous une minute)", valeurUnite(q.l, v, g.Param.Unite), q.T(phraseOrigine[origine])), nil
}

// valeurUnite : « 15 % », « 20 jours », « 1,5 ».
func valeurUnite(l i18n.Langue, v float64, unite string) string {
	if unite == "" {
		return formatSeuil(v)
	}
	return formatSeuil(v) + " " + i18n.T(l, unite)
}
