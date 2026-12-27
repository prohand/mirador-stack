// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"math"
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
		machines = append(machines, lienBase{m, lienMachine(m), i18n.Tf(l, "%d base(s)", n)})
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

// activiteBases : petite courbe des dernières 24 h, un point par demi-heure.
// Une requête par moteur présent.
func (c *Console) activiteBases(ctx context.Context, bases []baseSuivie, t time.Time) {
	if c.lecteur == nil {
		return
	}
	par, moteurs := map[string]*baseSuivie{}, map[string]bool{}
	for i := range bases {
		b := &bases[i]
		par[b.Machine+"\x00"+b.Job] = b
		switch {
		case b.Postgres():
			moteurs["pg_stat_database_xact_commit"] = true
		case b.Redis():
			moteurs["redis_commands_processed_total"] = true
		case b.Mongo():
			moteurs["mongodb_op_counters_total"] = true
		default:
			moteurs["mysql_global_status_queries"] = true
		}
	}
	const pas, duree = 30 * time.Minute, 24 * time.Hour
	debut := t.Add(-duree)
	for serie := range moteurs {
		courbes, _, err := c.lecteur.Plage(ctx, `sum by (instance, job) (rate(`+serie+`[30m]))`, debut, t, pas)
		if err != nil {
			c.lectureRatee(ctx, "activité des bases", err)
			continue
		}
		for _, cb := range courbes {
			b := par[cb.Etiquettes.Get("instance")+"\x00"+cb.Etiquettes.Get("job")]
			if b == nil {
				continue
			}
			for _, x := range cb.V {
				if !math.IsNaN(x) && !math.IsInf(x, 0) {
					b.Pic = max(b.Pic, x)
				}
			}
			if b.Pic <= 0 || len(cb.V) < 3 {
				continue
			}
			var s strings.Builder
			for i, x := range cb.V {
				if math.IsNaN(x) || math.IsInf(x, 0) {
					continue
				}
				fmt.Fprintf(&s, "%.1f,%.1f ", float64(cb.T[i]-debut.UnixMilli())/float64(duree/time.Millisecond)*200, 27-x/b.Pic*25)
			}
			b.Activite = strings.TrimSpace(s.String())
		}
	}
}
