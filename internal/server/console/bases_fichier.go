// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Bases en fichier, SQLite et DuckDB (SPEC § 427) : trouvées par l'assistant
// root de l'agent. Pas de serveur à interroger, donc pas de connexions ni de
// requêtes : taille, progression, journal et dernière écriture.

const (
	parFichier         = `max by (instance, conteneur, chemin) `
	exprFichiersBases  = `max by (instance, conteneur, chemin, moteur, programme) (timestamp(mirador_base_fichier_info))`
	exprFichiersTrouve = `count(mirador_base_fichier_info)`

	maxFichiersBases = 500
	petiteBase       = 1 << 20
	// Mêmes seuils que l'alerte JournalBaseGonfle.
	journalGonfle = 1e9
)

var moteursFichier = map[string]string{"sqlite": "SQLite", "duckdb": "DuckDB"}

// baseFichier : une ligne du tableau.
type baseFichier struct {
	Machine, Chemin, Conteneur, Moteur, Programme string

	Octets, Journal int64
	Prise           int64 // octets gagnés en 7 jours
	Connue          bool  // mesurée il y a 7 jours
	Ecriture        time.Time
	Ouverte         bool
	SansSauvegarde  bool
}

func (b baseFichier) Nom() string     { return path.Base(b.Chemin) }
func (b baseFichier) Dossier() string { return path.Dir(b.Chemin) }

// LienConteneur : vide si l'agent n'a que l'identifiant (il ne lit pas Docker) :
// ce conteneur n'a pas de fiche, le lien menait à « introuvable » (SPEC § 468).
func (b baseFichier) LienConteneur() string {
	if len(b.Conteneur) == 12 && strings.Trim(b.Conteneur, "0123456789abcdef") == "" {
		return ""
	}
	return lienConteneur(b.Machine, b.Conteneur)
}

// JournalGonfle : le journal n'est plus vidé dans la base.
func (b baseFichier) JournalGonfle() bool {
	return b.Journal >= journalGonfle && b.Journal > b.Octets/2
}

// MontrerJournal : un journal de quelques Mo est normal, il n'apprend rien ;
// sauf pour une base neuve, dont toutes les données y sont encore.
func (b baseFichier) MontrerJournal() bool {
	return b.Journal >= 16<<20 || b.Journal > max(b.Octets, petiteBase)
}

// lireBasesFichier : les plus grosses d'abord, les petites à part.
func (c *Console) lireBasesFichier(ctx context.Context, t time.Time) (grandes, petites []baseFichier) {
	ech, err := c.instant(ctx, exprFichiersBases, t)
	if err != nil {
		if !errors.Is(err, errSansMetriques) {
			c.lectureRatee(ctx, "bases en fichier", err)
		}
		return nil, nil
	}
	// Programme changé : deux séries pendant quelques minutes, la plus
	// récente compte.
	slices.SortStableFunc(ech, func(a, b alertes.Echantillon) int { return cmp.Compare(b.Valeur, a.Valeur) })
	anciens := c.anciensNoms()
	cle := func(e alertes.Echantillon) string {
		g := e.Etiquettes.Get
		return g("instance") + "\x00" + g("conteneur") + "\x00" + g("chemin")
	}
	par := map[string]*baseFichier{}
	for _, e := range ech {
		g := e.Etiquettes.Get
		moteur := moteursFichier[g("moteur")]
		if g("instance") == "" || g("chemin") == "" || moteur == "" || anciens[g("instance")] != "" || par[cle(e)] != nil || len(par) >= maxFichiersBases {
			continue
		}
		par[cle(e)] = &baseFichier{Machine: g("instance"), Chemin: g("chemin"), Conteneur: g("conteneur"), Moteur: moteur, Programme: g("programme")}
	}
	if len(par) == 0 {
		return nil, nil
	}
	lire := func(expr string, f func(b *baseFichier, v float64)) {
		ech, err := c.instant(ctx, parFichier+`(`+expr+`)`, t)
		if err != nil {
			c.lectureRatee(ctx, "bases en fichier", err)
			return
		}
		for _, e := range ech {
			// Valeurs venues d'un agent : une valeur absurde est ignorée.
			if b := par[cle(e)]; b != nil && e.Valeur >= 0 && e.Valeur < 1e18 {
				f(b, e.Valeur)
			}
		}
	}
	lire(`mirador_base_fichier_octets`, func(b *baseFichier, v float64) { b.Octets = int64(v) })
	lire(`mirador_base_fichier_journal_octets`, func(b *baseFichier, v float64) { b.Journal = int64(v) })
	lire(`mirador_base_fichier_ouverte`, func(b *baseFichier, v float64) { b.Ouverte = v == 1 })
	lire(`mirador_base_fichier_ecriture_timestamp_seconds`, func(b *baseFichier, v float64) {
		if v > 0 && v < 1e11 {
			b.Ecriture = time.Unix(int64(v), 0)
		}
	})
	lire(`last_over_time(mirador_base_fichier_octets`+fenetreBases+` offset 7d)`, func(b *baseFichier, v float64) {
		b.Prise, b.Connue = b.Octets-int64(v), true
	})
	for _, b := range par {
		if b.Octets+b.Journal < petiteBase {
			petites = append(petites, *b)
		} else {
			grandes = append(grandes, *b)
		}
	}
	for _, l := range [][]baseFichier{grandes, petites} {
		slices.SortFunc(l, func(a, b baseFichier) int {
			return cmp.Or(cmp.Compare(b.Octets, a.Octets), comparerNaturel(a.Machine, b.Machine), cmp.Compare(a.Chemin, b.Chemin), cmp.Compare(a.Conteneur, b.Conteneur))
		})
	}
	return grandes, petites
}

// fichiersDuConteneur : ce conteneur a-t-il une base en fichier ?
func (c *Console) fichiersDuConteneur(ctx context.Context, machine, nom string, t time.Time) bool {
	ech, err := c.instant(ctx, `count(mirador_base_fichier_info{instance=`+strconv.Quote(machine)+`, conteneur=`+strconv.Quote(nom)+`})`, t)
	return err == nil && len(ech) > 0
}

// nonCherchee : machine où les bases en fichier ne sont pas cherchées, ou
// pas partout (SPEC § 434). Avant, rien ne le disait : la base manquait.
type nonCherchee struct {
	Machine, Raison string
	Refus           int // programmes que l'assistant n'a pas pu regarder
}

// versionBasesFichier : premier assistant root qui les cherche.
const versionBasesFichier = "0.39.0"

// basesNonCherchees : machines Linux seulement (node_os_info), les seules où
// l'assistant root existe. Recherche coupée exprès sur la machine : non
// signalée.
func (c *Console) basesNonCherchees(ctx context.Context, t time.Time) (l []nonCherchee) {
	linux := c.parEtiquette(ctx, `max by (instance) (node_os_info)`, t, "instance")
	if len(linux) == 0 {
		return nil
	}
	racines := c.racines(ctx, t)
	refus := c.parEtiquette(ctx, `max by (instance) (mirador_bases_fichier_refus)`, t, "instance")
	anciens := c.anciensNoms()
	for m := range linux {
		if anciens[m] != "" {
			continue
		}
		r, a := racines[m]
		switch {
		case !a:
			l = append(l, nonCherchee{Machine: m, Raison: "assistant root pas installé"})
		case r.Ancien():
			l = append(l, nonCherchee{Machine: m, Raison: "assistant root arrêté"})
		case plusRecente(versionBasesFichier, r.Version):
			l = append(l, nonCherchee{Machine: m, Raison: "assistant root trop ancien"})
		case refus[m] > 0:
			l = append(l, nonCherchee{Machine: m, Raison: "installation trop ancienne : il manque un droit à l'assistant root", Refus: int(refus[m])})
		}
	}
	slices.SortFunc(l, func(a, b nonCherchee) int { return comparerNaturel(a.Machine, b.Machine) })
	return l
}
