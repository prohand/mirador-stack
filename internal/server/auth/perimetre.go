// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Périmètre d'un compte (SPEC § 176) : un compte « lecture » peut être
// limité aux machines d'un ou de plusieurs sites, ou d'un ou de plusieurs
// groupes. Il ne voit alors que leurs machines, alertes, métriques et logs ;
// toute autre page lui est refusée.

// Sortes de périmètre.
const (
	PerimetreSite   = "site"
	PerimetreGroupe = "groupe"
)

// PerimetreValeursMax : sites ou groupes d'un périmètre.
const PerimetreValeursMax = 20

// Perimetre : Sorte vide = tout le parc.
type Perimetre struct {
	Sorte   string   // site ou groupe
	Valeurs []string // triées, sans doublon
}

// même forme que les noms de groupe (flotte) et de site.
var formatValeurPerimetre = regexp.MustCompile(`^[A-Za-z0-9._-]{1,63}$`)

// LirePerimetre : « site:a,b », « groupe:x » ou vide.
func LirePerimetre(s string) (Perimetre, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Perimetre{}, nil
	}
	sorte, liste, ok := strings.Cut(s, ":")
	if !ok || (sorte != PerimetreSite && sorte != PerimetreGroupe) {
		return Perimetre{}, errors.New("périmètre : « site:NOM » ou « groupe:NOM »")
	}
	p := Perimetre{Sorte: sorte}
	for _, v := range strings.Split(liste, ",") {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if !formatValeurPerimetre.MatchString(v) {
			return Perimetre{}, errors.New("périmètre : nom de site ou de groupe invalide")
		}
		if !slices.Contains(p.Valeurs, v) {
			p.Valeurs = append(p.Valeurs, v)
		}
	}
	if len(p.Valeurs) == 0 {
		return Perimetre{}, errors.New("périmètre : au moins un site ou un groupe")
	}
	if len(p.Valeurs) > PerimetreValeursMax {
		return Perimetre{}, errors.New("périmètre : 20 sites ou groupes au plus")
	}
	slices.Sort(p.Valeurs)
	return p, nil
}

// Limite : le compte est-il limité ?
func (p Perimetre) Limite() bool { return p.Sorte != "" }

// Texte : forme enregistrée (« site:a,b »), vide sans limite.
func (p Perimetre) Texte() string {
	if !p.Limite() {
		return ""
	}
	return p.Sorte + ":" + strings.Join(p.Valeurs, ",")
}

// Contient : une machine de ce site et de ce groupe est-elle dans le
// périmètre ? (Toujours vrai sans limite.)
func (p Perimetre) Contient(site, groupe string) bool {
	switch p.Sorte {
	case "":
		return true
	case PerimetreSite:
		return slices.Contains(p.Valeurs, site)
	case PerimetreGroupe:
		return slices.Contains(p.Valeurs, groupe)
	}
	return false
}

// PerimetreDe : périmètre du compte. Illisible (base modifiée à la main) :
// aucune machine, jamais tout le parc.
func PerimetreDe(u Utilisateur) Perimetre {
	if u.Perimetre == "" {
		return Perimetre{}
	}
	p, err := LirePerimetre(u.Perimetre)
	if err != nil {
		return Perimetre{Sorte: PerimetreSite, Valeurs: nil}
	}
	return p
}

// DefinirPerimetre limite un compte « lecture » (vide : tout le parc). Un
// administrateur n'a pas de périmètre (il peut tout changer).
func DefinirPerimetre(ctx context.Context, db *sql.DB, nom, perimetre, qui, adresse string, t time.Time) error {
	p, err := LirePerimetre(perimetre)
	if err != nil {
		return err
	}
	u, err := LireUtilisateur(ctx, db, nom)
	if err != nil {
		return err
	}
	if p.Limite() && u.Role != RoleLecture {
		return errors.New("périmètre : seulement pour un compte « lecture »")
	}
	if u.Perimetre == p.Texte() {
		return nil
	}
	return modifier(ctx, db, nom, "utilisateur_perimetre", u.Perimetre, p.Texte(), qui, adresse, t, false,
		`UPDATE utilisateurs SET perimetre = ? WHERE nom = ?`, p.Texte())
}
