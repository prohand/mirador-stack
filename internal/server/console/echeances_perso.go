// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

// Échéances écrites à la main (SPEC § 500) : formulaire de la page Échéances,
// rappel et résumé de la semaine.

// EcheanceARappeler : le jour du rappel est arrivé.
type EcheanceARappeler struct {
	Nom, Genre string
	Jours      int
}

// EcheancesARappeler : pour la règle EcheanceProche et « À regarder ».
func EcheancesARappeler(ctx context.Context, db *sql.DB, t time.Time) (out []EcheanceARappeler) {
	es, err := flotte.EcheancesPerso(ctx, db)
	if err != nil {
		return nil
	}
	a, m, j := t.In(fuseau.Load()).Date()
	auj := time.Date(a, m, j, 0, 0, 0, 0, time.UTC)
	vus := map[[2]string]bool{} // même nom et même genre : la plus proche (une seule série)
	for _, e := range es {
		if n, ok := e.ARappeler(auj); ok && !vus[[2]string{e.Nom, e.Genre}] {
			vus[[2]string{e.Nom, e.Genre}] = true
			out = append(out, EcheanceARappeler{Nom: e.Nom, Genre: e.Genre, Jours: n})
		}
	}
	return out
}

func (c *Console) ligneResumeEcheancesPerso(ctx context.Context, t time.Time, l i18n.Langue) string {
	var noms []string
	es, err := flotte.EcheancesPerso(ctx, c.db)
	c.lectureIncomplete(err, "ligneResumeEcheancesPerso")
	for _, e := range es {
		d, ok := e.Jour()
		if f := nouvelleDateFin(d, t); ok && f.Jours >= -7 && f.Jours <= joursEcheanceUrgent {
			noms = append(noms, e.Nom+" "+f.Jour(l))
		}
	}
	return ligneRapport(l, "📅 Contrats, licences et abonnements :", noms)
}

type choixRappel struct {
	Jours int
	Coche bool
}

// formeEcheance : le formulaire, vide ou rempli avec une ligne à modifier.
type formeEcheance struct {
	flotte.EcheancePerso
	Genres  []choixPersonne
	Rappels []choixRappel
}

func (c *Console) formeEcheance(ctx context.Context, q *req) formeEcheance {
	f := formeEcheance{EcheancePerso: flotte.EcheancePerso{Genre: flotte.GenresEcheancePerso[0], Rappel: 30}}
	if id, err := strconv.ParseInt(q.r.URL.Query().Get("modifier"), 10, 64); err == nil {
		if e, err := flotte.LireEcheancePerso(ctx, c.db, id); err == nil {
			f.EcheancePerso = e
		}
	}
	for _, g := range flotte.GenresEcheancePerso {
		f.Genres = append(f.Genres, choixPersonne{Valeur: g, Nom: q.T(echeance{Genre: g}.NomGenre()), Coche: g == f.Genre})
	}
	for _, n := range flotte.RappelsEcheancePerso {
		f.Rappels = append(f.Rappels, choixRappel{Jours: n, Coche: n == f.Rappel})
	}
	return f
}

// postEcheancePerso : écrire, repousser d'un an ou retirer. Pas de code 2FA :
// rien ne change sur une machine.
func (c *Console) postEcheancePerso(q *req) {
	ctx, f := q.r.Context(), champs{q}
	id, _ := strconv.ParseInt(f.texte("id"), 10, 64)
	var err error
	ok, vers := "", cheminEcheances
	switch f.texte("action") {
	case "ecrire":
		rappel, errR := strconv.Atoi(f.texte("ech_rappel"))
		if errR != nil {
			rappel = 0 // refusé par EcrireEcheancePerso
		}
		err = flotte.EcrireEcheancePerso(ctx, c.db, flotte.EcheancePerso{ID: id, Nom: f.texte("ech_nom"), Genre: f.texte("ech_genre"), Date: f.texte("ech_date"),
			Rappel: rappel, Note: f.texte("ech_note"), Auto: f.texte("ech_auto") != ""}, q.qui(), q.t)
		if ok = "échéance enregistrée"; err != nil && id != 0 {
			vers += "?modifier=" + strconv.FormatInt(id, 10)
		}
	case "repousser":
		var e flotte.EcheancePerso
		if e, err = flotte.LireEcheancePerso(ctx, c.db, id); err == nil {
			d, _ := e.Jour()
			e.Date = unAnApres(d).Format(time.DateOnly)
			err = flotte.EcrireEcheancePerso(ctx, c.db, e, q.qui(), q.t)
		}
		ok = "échéance repoussée d'un an"
	case "retirer":
		err = flotte.RetirerEcheancePerso(ctx, c.db, id, q.qui(), q.t)
		ok = "échéance retirée"
	default:
		err = errors.New("action inconnue")
	}
	c.retour(q, vers, err, ok)
}

// unAnApres : le 29 février devient le 28, pas le 1er mars.
func unAnApres(d time.Time) time.Time {
	n := d.AddDate(1, 0, 0)
	if n.Month() != d.Month() {
		n = n.AddDate(0, 0, -n.Day())
	}
	return n
}
