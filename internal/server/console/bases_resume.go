// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
)

// Haut de la page « Bases de données » (SPEC § 438) : quelques chiffres, ce
// qui reste à faire en une seule liste, et la tendance de chaque base. Avant,
// « machine sans sauvegarde » était répété sur chaque carte et cachait les
// vrais problèmes.

// lienBase : une base ou une machine citée dans « À faire ».
type lienBase struct{ Nom, Lien, Detail string }

// pointBase : une chose à faire, et pour qui.
type pointBase struct {
	Classe string // attention, ou vide : un conseil
	Titre  string
	Aide   string
	Lien   string // page où le régler
	Voir   string
	Qui    []lienBase
}

func ancreBase(machine, job string) string {
	return "base-" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, machine+"-"+job)
}

// resumer : chiffres du haut de page et liste « À faire ».
// basesRepliees : au-dessus de ce nombre de bases qui vont bien, elles passent
// en lignes à déplier (SPEC § 567) : la page était la plus longue au téléphone.
const basesRepliees = 2

// parEtat : bases qui vont bien (true) ou les autres.
func (v vueBases) parEtat(bien bool) []baseSuivie {
	var l []baseSuivie
	for _, b := range v.Bases {
		if (b.Etat == "ok") == bien {
			l = append(l, b)
		}
	}
	return l
}

// Repliees : bases montrées en une ligne. Grandes : celles en carte.
func (v vueBases) Repliees() []baseSuivie {
	if l := v.parEtat(true); len(l) > basesRepliees {
		return l
	}
	return nil
}

func (v vueBases) Grandes() []baseSuivie {
	if v.Repliees() == nil {
		return v.Bases
	}
	return v.parEtat(false)
}

func (v *vueBases) resumer(l i18n.Langue) {
	sansCopie, versions := map[string]int{}, []lienBase{}
	var exports, journaux []lienBase
	version := func(nom, moteur, version, lien string, f dateFin) {
		if f.Passee() || f.Proche() {
			versions = append(versions, lienBase{nom, lien, moteur + " " + version + ", " + i18n.Tf(l, "correctifs jusqu'au %s", f.Jour(l))})
		}
	}
	for _, b := range v.Bases {
		switch b.Etat {
		case "erreur":
			v.NbErreur++
		case "attention":
			v.NbAttention++
		case "gris":
			v.NbGris++
		}
		v.Place += int64(b.Taille)
		if b.PriseConnue {
			v.Prise, v.PriseConnue = v.Prise+b.PriseOctets(), true
		}
		if b.SansCopie {
			sansCopie[b.Machine]++
		}
		version(b.Titre(), b.Moteur, b.Version, "#"+b.Ancre(), b.Support)
		if v.SauvegardesSuivies && !b.Muette && b.ExportAttendu() {
			v.NbExportables++
			if b.Export != nil {
				v.NbExports++
			} else {
				exports = append(exports, lienBase{b.Titre(), "#" + b.Ancre(), b.Machine})
			}
		}
	}
	for _, b := range v.ASuivre {
		if b.SansSauvegarde {
			sansCopie[b.Machine]++
		}
		version(b.Nom, b.Moteur, b.Version, b.Lien(), b.Support)
	}
	for _, liste := range [][]baseFichier{v.Fichiers, v.Petits} {
		for _, b := range liste {
			v.Place += b.Octets + b.Journal
			if b.Connue {
				v.Prise, v.PriseConnue = v.Prise+b.Prise, true
			}
			if b.SansSauvegarde {
				sansCopie[b.Machine]++
			}
			if b.JournalGonfle() {
				journaux = append(journaux, lienBase{b.Nom(), "#fichiers", b.Machine})
			}
		}
	}
	ajouter := func(p pointBase, qui []lienBase) {
		if p.Qui = qui; len(qui) > 0 {
			v.AFaire = append(v.AFaire, p)
		}
	}
	var machines []lienBase
	for m, n := range sansCopie {
		machines = append(machines, lienBase{m, lienMachine(m), accorderTexteL(l, i18n.Tf(l, "%d base(s)", n))})
	}
	slices.SortFunc(machines, func(a, b lienBase) int { return comparerNaturel(a.Nom, b.Nom) })
	ajouter(pointBase{Classe: "attention", Titre: "Machines sans sauvegarde connue", Aide: "Si la machine est perdue, ses bases aussi.", Lien: "/backups", Voir: "Sauvegardes"}, machines)
	ajouter(pointBase{Classe: "attention", Titre: "Versions sans correctifs, ou bientôt", Aide: "Faire un export avant de changer de version."}, versions)
	ajouter(pointBase{Classe: "attention", Titre: "Journal jamais vidé", Aide: "Le journal d'une base en fichier grossit : un programme la garde ouverte en lecture. Le redémarrer suffit souvent."}, journaux)
	ajouter(pointBase{Titre: "Pas d'export connu", Aide: "Un export permet de reprendre une seule base, sans remonter toute la machine."}, exports)
}

// dernieresReponses : depuis quand une base ne répond plus. Lu seulement s'il
// y en a une.
func (c *Console) dernieresReponses(ctx context.Context, bases []baseSuivie, t time.Time) {
	if !slices.ContainsFunc(bases, baseSuivie.Perdue) {
		return
	}
	vus := c.parEtiquette(ctx, `max by (instance, job) (max_over_time(timestamp({__name__=~"`+seriesUp+`"} == 1)[7d:10m]))`, t, "instance", "job")
	for i := range bases {
		if b := &bases[i]; b.Perdue() {
			if v, ok := vus[b.Machine+"\x00"+b.Job]; ok {
				b.ReponduLe = time.Unix(int64(v), 0)
			} else {
				b.SansReponse = true
			}
		}
	}
}

// Perdue : la base, ou ce qui la lit, ne répond plus.
func (b baseSuivie) Perdue() bool { return b.Muette || b.injoignable }
