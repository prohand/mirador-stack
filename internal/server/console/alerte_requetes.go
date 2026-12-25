// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/cyber"
)

// Alerte « Attaques web » : les requêtes faites par l'adresse (SPEC § 382).

const requetesMontrees = 50

type requeteAttaque struct {
	Genre, Page   string
	Code, N       int
	Reponse, Etat string // en clair, couleur de la pastille
	Dernier       time.Time
}

type requetesAlerte struct {
	Adresse          string
	L                []requeteAttaque
	Total, Repondues int // requêtes ; dont une page a répondu
	Lignes, SansPage int // lignes en tout ; requêtes dont la page n'est pas gardée
	Inconnues        int // réponse pas gardée
}

// requetesDe : nil pour les autres règles.
func (c *Console) requetesDe(ctx context.Context, a *alertes.Alerte, t time.Time) *requetesAlerte {
	if a.Regle != "AttaquesWeb" {
		return nil
	}
	r := &requetesAlerte{Adresse: a.Etiquettes.Get("adresse")}
	if r.Adresse == "-" {
		r.Adresse = ""
	}
	if !a.Fin.IsZero() {
		t = a.Fin
	}
	// La règle compte l'heure écoulée : ce qui l'a déclenchée est avant.
	l, err := cyber.Details(ctx, c.db, cyber.WebAttaque, a.Machine(), r.Adresse, a.Debut.Add(-time.Hour), t, 1000)
	if err != nil {
		c.journal.Warn("requêtes d'une alerte", "erreur", err)
		return nil
	}
	for _, x := range l {
		y := lireRequeteAttaque(x)
		r.Total += y.N
		if y.Code == 0 {
			r.Inconnues += y.N
		}
		if y.Page == "" {
			r.SansPage += y.N
			continue
		}
		if y.Etat == "attention" {
			r.Repondues += y.N
		}
		r.L = append(r.L, y)
	}
	// Une page qui a répondu est à regarder : en tête.
	slices.SortStableFunc(r.L, func(a, b requeteAttaque) int {
		if x, y := a.Etat == "attention", b.Etat == "attention"; x != y {
			if x {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.N, a.N)
	})
	r.Lignes = len(r.L)
	r.L = r.L[:min(len(r.L), requetesMontrees)]
	return r
}

// lireRequeteAttaque : « genre · site/page · code » (apresAttaquesWeb).
// Coupé à 200 caractères, le code peut manquer.
func lireRequeteAttaque(x cyber.Evenement) requeteAttaque {
	genre, page, _ := strings.Cut(x.Detail, " · ")
	r := requeteAttaque{Genre: titresAttaque[genre], N: x.N, Dernier: x.Dernier}
	r.Page = page
	if i := strings.LastIndex(page, " · "); i >= 0 {
		if n, err := strconv.Atoi(page[i+len(" · "):]); err == nil {
			r.Page, r.Code = page[:i], n
			if n == 0 { // trop de pages différentes : l'agent n'a gardé que le nombre
				r.Page = ""
			}
		}
	}
	switch {
	case r.Code == 0:
	case genre == "connexion" && r.Code == 200: // seul cas envoyé par l'agent
		r.Reponse = "mot de passe refusé"
	case r.Code < 300:
		r.Reponse, r.Etat = "la page a répondu", "attention"
	case r.Code < 400:
		r.Reponse = "renvoyé ailleurs"
	case r.Code == 404 || r.Code == 410:
		r.Reponse = "n'existe pas"
	case r.Code == 429:
		r.Reponse = "trop de demandes"
	case r.Code < 500:
		r.Reponse = "refusé"
	default:
		r.Reponse = "erreur du site"
	}
	return r
}
