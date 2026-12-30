// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/notif"
)

// Calendrier des silences et maintenances (demande du 20/12, SPEC § 248.5) :
// un mois en grille (semaines du lundi au dimanche), en tête de la page
// « Silences et maintenances ». Chaque jour montre les fenêtres qui le
// touchent : maintenances (récurrentes comprises) et silences. Calculé à
// l'affichage à partir des listes déjà lues pour la page : rien en base.

// elemCal : une fenêtre dans un jour.
type elemCal struct {
	Heure, Texte, Titre string
	Classe              string // "maint" ou "silence"
	Lien                string
	EnCours             bool
}

// jourCal : une case de la grille.
type jourCal struct {
	Num        int
	HorsMois   bool
	Aujourdhui bool
	Elements   []elemCal
	Plus       int // fenêtres en plus de maxParJourCal
}

// calendrier : le mois montré et ses voisins.
type calendrier struct {
	Titre               string // « décembre 2026 »
	Precedent, Suivant  string // ?mois=AAAA-MM
	EstCeMois           bool
	Semaines            [][]jourCal
	JoursSemaine        []string
	NbMaint, NbSilences int
}

const (
	maxParJourCal  = 4
	maxFenetresCal = 400 // par maintenance récurrente (un mois : 31 au plus)
)

// cibleCourte : cible d'un silence ou d'une maintenance, en peu de mots
// (machines, règle), sinon le texte brut coupé.
func cibleCourte(l i18n.Langue, texte string) string {
	if s, ok := decomposerCible(texte); ok {
		if c := lireCibleClaire(texte); c.Genre == "Site" || c.Genre == "Groupe" {
			return c.EnTexte(l)
		}
		m := s.Machines
		t := strings.Join(m[:min(len(m), 2)], ", ")
		if len(m) > 2 {
			t += fmt.Sprintf(" +%d", len(m)-2)
		}
		if s.Regle != "" {
			if t != "" {
				t += " · "
			}
			t += i18n.T(l, libelleRegle(s.Regle))
		}
		if t != "" {
			return t
		}
	}
	if r := []rune(texte); len(r) > 40 {
		return string(r[:39]) + "…"
	}
	return texte
}

// moisDemande : premier jour du mois « AAAA-MM » (sinon le mois de t), dans
// le fuseau de l'interface ; borné à ±24 mois autour de t.
func moisDemande(s string, t time.Time, loc *time.Location) time.Time {
	tl := t.In(loc)
	courant := time.Date(tl.Year(), tl.Month(), 1, 0, 0, 0, 0, loc)
	m, err := time.ParseInLocation("2006-01", s, loc)
	if err != nil || m.Before(courant.AddDate(-2, 0, 0)) || m.After(courant.AddDate(2, 0, 0)) {
		return courant
	}
	return m
}

// calendrierL : grille du mois demandé, dans la langue l.
func calendrierL(l i18n.Langue, mois string, silences []notif.Silence, maints []notif.Maintenance, t time.Time) calendrier {
	loc := fuseau.Load()
	debutMois := moisDemande(mois, t, loc)
	finMois := debutMois.AddDate(0, 1, 0)
	// Grille : du lundi de la première semaine au dimanche de la dernière.
	decal := (int(debutMois.Weekday()) + 6) % 7
	debutGrille := debutMois.AddDate(0, 0, -decal)
	nbJours := int(finMois.Sub(debutGrille).Hours()/24+0.5) + 6
	nbJours -= nbJours % 7
	finGrille := debutGrille.AddDate(0, 0, nbJours)
	tl := t.In(loc)
	c := calendrier{Titre: moisL(l, debutMois), Precedent: debutMois.AddDate(0, -1, 0).Format("2006-01"),
		Suivant: debutMois.AddDate(0, 1, 0).Format("2006-01"), EstCeMois: debutMois.Year() == tl.Year() && debutMois.Month() == tl.Month()}
	for _, j := range []string{"lun", "mar", "mer", "jeu", "ven", "sam", "dim"} {
		c.JoursSemaine = append(c.JoursSemaine, i18n.T(l, j))
	}
	jours := make([]jourCal, nbJours)
	for i := range jours {
		d := debutGrille.AddDate(0, 0, i)
		jours[i] = jourCal{Num: d.Day(), HorsMois: d.Month() != debutMois.Month(),
			Aujourdhui: d.Year() == tl.Year() && d.YearDay() == tl.YearDay()}
	}
	// placer : la fenêtre [de, a) dans chaque jour qu'elle touche.
	placer := func(de, a time.Time, e elemCal) {
		for i := range jours {
			jd := debutGrille.AddDate(0, 0, i)
			jf := jd.AddDate(0, 0, 1)
			if !a.After(jd) || !de.Before(jf) {
				continue
			}
			x := e
			switch {
			case !de.Before(jd): // commence ce jour-là
				x.Heure = de.In(loc).Format("15:04")
			default:
				x.Heure = "…"
			}
			x.EnCours = !t.Before(de) && t.Before(a)
			if len(jours[i].Elements) < maxParJourCal {
				jours[i].Elements = append(jours[i].Elements, x)
			} else {
				jours[i].Plus++
			}
		}
	}
	periode := func(de, a time.Time) string {
		f := "02/01 15:04"
		return de.In(loc).Format(f) + " → " + a.In(loc).Format(f)
	}
	for _, m := range maints {
		fen := [][2]time.Time{{m.Debut, m.Fin}}
		if m.Recurrence != nil {
			fen = m.Recurrence.Fenetres(debutGrille, finGrille, maxFenetresCal)
		}
		for _, f := range fen {
			if !f[1].After(debutGrille) || !f[0].Before(finGrille) {
				continue
			}
			c.NbMaint++
			titre := i18n.T(l, "Maintenance") + i18n.T(l, " : ") + lireCibleClaire(m.Cible).EnTexte(l) + " — " + periode(f[0], f[1])
			if m.Commentaire != "" {
				titre += " — " + m.Commentaire
			}
			placer(f[0], f[1], elemCal{Texte: cibleCourte(l, m.Cible), Titre: titre, Classe: "maint",
				Lien: fmt.Sprintf("/mute?modifier=maintenance:%d#maintenance", m.ID)})
		}
	}
	for _, s := range silences {
		if !s.Fin.After(debutGrille) || !s.Debut.Before(finGrille) {
			continue
		}
		c.NbSilences++
		titre := i18n.T(l, "Silence") + i18n.T(l, " : ") + lireCibleClaire(s.Selecteur).EnTexte(l) + " — " + periode(s.Debut, s.Fin)
		if s.Commentaire != "" {
			titre += " — " + s.Commentaire
		}
		placer(s.Debut, s.Fin, elemCal{Texte: cibleCourte(l, s.Selecteur), Titre: titre, Classe: "silence",
			Lien: fmt.Sprintf("/mute?modifier=silence:%d#silence", s.ID)})
	}
	for i := 0; i < len(jours); i += 7 {
		c.Semaines = append(c.Semaines, jours[i:i+7])
	}
	return c
}

// moisL : « décembre 2026 » / « December 2026 ».
func moisL(l i18n.Langue, m time.Time) string {
	if l == i18n.EN {
		return m.Format("January 2006")
	}
	noms := [...]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}
	return noms[m.Month()-1] + " " + m.Format("2006")
}
