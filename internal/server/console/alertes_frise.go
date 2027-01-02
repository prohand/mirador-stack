// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"sort"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Historique des alertes (SPEC § 28, suite) : frise sur 24 h ou 7 jours (une
// ligne par machine, une barre par alerte, couleur de la gravité) et règles
// les plus bruyantes de la période, avec un lien pour régler leur seuil.

// barreFrise : une alerte sur la frise (unités : 0 à 1000 = la période).
type barreFrise struct {
	ID     int64
	X, L   float64
	Classe string // gravité
	Titre  string // infobulle
}

// ligneFrise : une machine et ses alertes de la période.
type ligneFrise struct {
	Machine, Lien string
	Nb            int
	Barres        []barreFrise
}

// regleBruyante : une règle et ce qu'elle a fait sonner sur la période.
type regleBruyante struct {
	Regle, LienHistorique string
	LienRegler, Regler    string // page où régler (modèle ou règle)
	Fois, Machines        int
	Duree                 time.Duration
}

// donneesFrise : bloc « historique » de la page Alertes.
type donneesFrise struct {
	Periode     string    // 24h ou 7j
	Graduations []string  // libellés, à intervalles égaux depuis le début
	Grille      []float64 // abscisses des graduations (0 à 1000)
	Lignes      []ligneFrise
	Bruyantes   []regleBruyante
	Total       int
	Coupee      bool // plus de lignes que maxLignesFrise
}

const (
	maxLignesFrise   = 25
	maxBruyantes     = 10
	maxAlertesFrise  = 5000
	largeurMinBarre  = 3.0 // une alerte courte reste visible
	sansMachineFrise = "(sans machine)"
)

func periodeFrise(p string) string {
	if p == "7j" {
		return p
	}
	return "24h"
}

// frise : historique de la période qui finit maintenant, dans la langue l.
func (c *Console) frise(ctx context.Context, lg i18n.Langue, periode string, t time.Time) donneesFrise {
	d := donneesFrise{Periode: periodeFrise(periode)}
	duree, pas, format := 24*time.Hour, 3*time.Hour, "15:04"
	if d.Periode == "7j" {
		duree, pas, format = 7*24*time.Hour, 24*time.Hour, "Mon 02"
	}
	loc := fuseau.Load()
	debut := t.Add(-duree)
	for g := debut; g.Before(t); g = g.Add(pas) {
		d.Graduations = append(d.Graduations, joursL(lg, g.In(loc).Format(format)))
		d.Grille = append(d.Grille, float64(g.Sub(debut))*1000/float64(duree))
	}
	as, err := alertes.HistoriquePeriode(ctx, c.db, debut, t, maxAlertesFrise)
	if err != nil {
		return d
	}
	if p := perimetreDe(ctx); p != nil { // compte limité (SPEC § 176)
		garde := as[:0]
		for _, a := range as {
			if p.voitAlerte(&a) {
				garde = append(garde, a)
			}
		}
		as = garde
	}
	d.Total = len(as)
	echelle := 1000 / float64(duree)
	parMachine := map[string]*ligneFrise{}
	parRegle := map[string]*regleBruyante{}
	machinesRegle := map[string]map[string]bool{}
	for _, a := range as {
		m := nomActuel(c.anciensNoms(), a.Machine()) // machine renommée : une seule ligne
		if m == "" {
			m = sansMachineFrise
		}
		l := parMachine[m]
		if l == nil {
			l = &ligneFrise{Machine: m}
			if m != sansMachineFrise {
				l.Lien = "/alerts?machine=" + url.QueryEscape(m)
			} else {
				l.Machine = i18n.T(lg, sansMachineFrise)
			}
			parMachine[m] = l
		}
		de, a2 := a.ActiveLe, a.Fin
		if a2.IsZero() || a2.After(t) {
			a2 = t
		}
		if de.Before(debut) {
			de = debut
		}
		x := float64(de.Sub(debut)) * echelle
		w := float64(a2.Sub(de)) * echelle
		if w < largeurMinBarre {
			w = largeurMinBarre
		}
		if x+w > 1000 {
			x = 1000 - w
		}
		l.Nb++
		l.Barres = append(l.Barres, barreFrise{ID: a.ID, X: x, L: w, Classe: a.Gravite,
			Titre: i18n.Message(lg, libelleRegle(a.Regle)) + " — " + a.ActiveLe.In(loc).Format("02/01 15:04") + ", " + i18n.Valeur(lg, dureeLisible(a2.Sub(a.ActiveLe)))})
		r := parRegle[a.Regle]
		if r == nil {
			r = &regleBruyante{Regle: a.Regle, LienHistorique: "/alerts?regle=" + url.QueryEscape(a.Regle)}
			parRegle[a.Regle] = r
			machinesRegle[a.Regle] = map[string]bool{}
		}
		r.Fois++
		r.Duree += a2.Sub(de)
		machinesRegle[a.Regle][m] = true
	}
	for _, l := range parMachine {
		d.Lignes = append(d.Lignes, *l)
	}
	sort.Slice(d.Lignes, func(i, j int) bool {
		if d.Lignes[i].Nb != d.Lignes[j].Nb {
			return d.Lignes[i].Nb > d.Lignes[j].Nb
		}
		return d.Lignes[i].Machine < d.Lignes[j].Machine
	})
	if len(d.Lignes) > maxLignesFrise {
		d.Lignes, d.Coupee = d.Lignes[:maxLignesFrise], true
	}
	// Règles : où régler (modèle ou règle libre).
	regles := map[string]alertes.Regle{}
	if rs, err := alertes.ListerRegles(ctx, c.db); err == nil {
		for _, r := range rs {
			regles[r.Nom] = r
		}
	}
	for nom, r := range parRegle {
		r.Machines = len(machinesRegle[nom])
		if rg, ok := regles[nom]; ok {
			r.LienRegler, r.Regler = lienRegler(lg, rg)
		}
		d.Bruyantes = append(d.Bruyantes, *r)
	}
	sort.Slice(d.Bruyantes, func(i, j int) bool {
		if d.Bruyantes[i].Fois != d.Bruyantes[j].Fois {
			return d.Bruyantes[i].Fois > d.Bruyantes[j].Fois
		}
		return d.Bruyantes[i].Duree > d.Bruyantes[j].Duree
	})
	if len(d.Bruyantes) > maxBruyantes {
		d.Bruyantes = d.Bruyantes[:maxBruyantes]
	}
	return d
}

// joursL : noms de jours dans une langue (Go les écrit en anglais).
func joursL(l i18n.Langue, s string) string {
	if l == i18n.EN {
		return s
	}
	return joursFr(s)
}

// joursFr : noms de jours anglais de Go → français (« Mon 02 » → « lun 02 »).
func joursFr(s string) string {
	for en, fr := range map[string]string{"Mon": "lun", "Tue": "mar", "Wed": "mer", "Thu": "jeu", "Fri": "ven", "Sat": "sam", "Sun": "dim"} {
		if len(s) >= 3 && s[:3] == en {
			return fr + s[3:]
		}
	}
	return s
}

// etiquettesVariables : étiquettes qui peuvent changer d'une fois à l'autre
// pour la même alerte : gravité, nom et rangement de la machine (les machines
// sont déjà choisies par la requête), état du moment. Toutes les autres (port,
// compte, adresse, disque…) distinguent deux alertes d'une même règle.
var etiquettesVariables = map[string]bool{"alertname": true, "severity": true, "gravite": true,
	"instance": true, "host": true, "src_ip": true, "site": true, "env": true, "groupe": true, "job": true,
	"state": true, "restart_policy": true, "image": true, "project": true, "version": true}

// friseAlerte : frise des 24 h avant fin pour une règle oui/non (SPEC §
// 224.10) : quand la même alerte (même règle, même machine, même sonde…)
// était ouverte. Remplace la courbe 0/1, qui ne disait rien de plus.
// Coût : une requête SQL de 200 lignes au plus, à l'affichage seulement. Les
// 24 h sont dans la requête : sinon une alerte ancienne d'une règle bruyante
// avait une frise vide (revue du 02/01).
func (c *Console) friseAlerte(ctx context.Context, lg i18n.Langue, a *alertes.Alerte, fin time.Time) donneesFrise {
	const duree, pas = 24 * time.Hour, 3 * time.Hour
	d := donneesFrise{Periode: "24h"}
	loc := fuseau.Load()
	debut := fin.Add(-duree)
	for g := debut; g.Before(fin); g = g.Add(pas) {
		d.Graduations = append(d.Graduations, g.In(loc).Format("15:04"))
		d.Grille = append(d.Grille, float64(g.Sub(debut))*1000/float64(duree))
	}
	as, err := alertes.HistoriqueFiltre(ctx, c.db, alertes.Filtre{Regle: a.Regle, Machines: c.nomsDe(nomActuel(c.anciensNoms(), a.Machine())), Coupures: perimetreDe(ctx).coupuresVues(), Activees: true, Depuis: debut, Jusqua: fin, Limite: 200})
	if err != nil {
		return d
	}
	ligne := ligneFrise{Machine: a.Machine()}
	echelle := 1000 / float64(duree)
	for _, x := range as {
		if !memeAlerte(a, &x) {
			continue
		}
		de, f := x.ActiveLe, x.Fin
		if f.IsZero() || f.After(fin) {
			f = fin
		}
		if !f.After(debut) || !de.Before(fin) {
			continue // hors des 24 h
		}
		if de.Before(debut) {
			de = debut
		}
		px, w := float64(de.Sub(debut))*echelle, float64(f.Sub(de))*echelle
		if w < largeurMinBarre {
			w = largeurMinBarre
		}
		if px+w > 1000 {
			px = 1000 - w
		}
		ligne.Nb++
		ligne.Barres = append(ligne.Barres, barreFrise{ID: x.ID, X: px, L: w, Classe: x.Gravite,
			Titre: x.ActiveLe.In(loc).Format("02/01 15:04") + ", " + i18n.Valeur(lg, dureeLisible(f.Sub(x.ActiveLe)))})
	}
	d.Total = ligne.Nb
	d.Lignes = []ligneFrise{ligne}
	return d
}

// memeAlerte : même alerte au sens des étiquettes qui la distinguent.
func memeAlerte(a, b *alertes.Alerte) bool {
	// Une sonde garde son nom quand on change son type ou sa cible.
	sonde := a.Etiquettes.Get("sonde") != ""
	meme := true
	comparer := func(l labels.Label) {
		if etiquettesVariables[l.Name] || sonde && (l.Name == "type" || l.Name == "cible") {
			return
		}
		meme = meme && a.Etiquettes.Get(l.Name) == b.Etiquettes.Get(l.Name)
	}
	a.Etiquettes.Range(comparer)
	b.Etiquettes.Range(comparer)
	return meme
}
