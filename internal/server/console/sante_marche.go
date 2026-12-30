// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strconv"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/marche"
)

// Santé de Mirador : arrêts imprévus et tâches relancées après une erreur
// (SPEC § 552 et 553). Orange pendant un jour, puis l'historique suffit.
const alerteMarche = 24 * time.Hour

// CauseArret : pourquoi Mirador s'est arrêté, en clair (aussi dans le message
// envoyé au redémarrage).
func CauseArret(a marche.Arret) string {
	switch a.Cause {
	case marche.Maj:
		return "mise à jour"
	case marche.Demande:
		return "arrêt demandé"
	case marche.Erreur:
		return "erreur du programme"
	case marche.Machine:
		return "la machine a redémarré brutalement"
	}
	return "arrêté net, souvent par manque de mémoire ou « docker kill »"
}

// DureeArret : un arrêt imprévu est connu à une minute près.
func DureeArret(a marche.Arret) string {
	if d := a.Duree(); d >= time.Minute {
		return dureeLisible(d)
	}
	return "moins d'une minute"
}

// arretVu : une ligne du volet « Arrêts de Mirador ».
type arretVu struct {
	Le                            int64
	Duree, Cause, Detail, Version string
	Imprevu                       bool
}

func (c *Console) arretsVus(l i18n.Langue) []arretVu {
	if c.opt.Arrets == nil {
		return nil
	}
	var out []arretVu
	for _, a := range c.opt.Arrets() {
		out = append(out, arretVu{Le: a.Le, Duree: i18n.Valeur(l, i18n.T(l, DureeArret(a))), Cause: i18n.T(l, CauseArret(a)),
			Detail: a.Detail, Version: versionCourte(a.Version), Imprevu: a.Imprevu()})
	}
	return out
}

// lignesMarche : rien tant que tout va bien (la page est déjà longue).
func (c *Console) lignesMarche(t time.Time) []ligneSante {
	var out []ligneSante
	if c.opt.Arrets != nil {
		n := 0
		var dernier marche.Arret
		for _, a := range c.opt.Arrets() {
			if a.Imprevu() && t.Sub(time.Unix(a.Repris, 0)) < alerteMarche {
				if n++; n == 1 {
					dernier = a
				}
			}
		}
		if n > 0 {
			out = append(out, ligneSante{Etat: "attention", Icone: "attention", Nom: "Arrêt imprévu de Mirador", Reserve: true,
				Alerte:   CauseArret(dernier),
				Sous:     "il y a " + dureeLisible(t.Sub(time.Unix(dernier.Repris, 0))),
				Chiffres: []chiffreSante{{strconv.Itoa(n), accordSimple(n, "arrêt en 24 h", "arrêts en 24 h")}}, Lien: "#arrets", LienTexte: "Historique"})
		}
	}
	if l, _ := c.opt.Gardien.Etat(); len(l) > 0 && t.Sub(l[0].Le) < alerteMarche {
		n := 0
		for _, i := range l {
			if t.Sub(i.Le) < alerteMarche {
				n++
			}
		}
		out = append(out, ligneSante{Etat: "attention", Icone: "attention", Nom: "Tâche relancée après une erreur", Reserve: true,
			Alerte: l[0].Tache, Sous: "repartie toute seule · il y a " + dureeLisible(t.Sub(l[0].Le)),
			Chiffres: []chiffreSante{{strconv.Itoa(n), accordSimple(n, "erreur en 24 h", "erreurs en 24 h")}}, Lien: "/logs?q=erreur+imprévue", LienTexte: "Logs"})
	}
	return out
}
