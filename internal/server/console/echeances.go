// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/finsupport"
	"mirador-stack/internal/server/flotte"
)

// Garantie et fin de support (SPEC § 280) : la fin de support vient du
// système lu par l'agent (table livrée avec le serveur) ou d'une date
// saisie ; la garantie est toujours saisie. Module désactivable : décoché,
// rien n'est lu ni montré, les dates saisies restent en base.

const cleModuleEcheances = "echeances"

func (c *Console) echeancesActif() bool { return !c.modulesCaches()[cleModuleEcheances] }

// Délais avant une échéance.
const (
	joursEcheanceProche = 90  // en couleur, résumé de la semaine
	joursEcheanceListe  = 180 // carte « À prévoir » de l'inventaire
	joursEcheanceUrgent = 30  // « À regarder » de la vue d'ensemble
)

// dateFin : une échéance, comptée en jours depuis aujourd'hui.
type dateFin struct {
	Le    time.Time // zéro : pas de date
	Jours int       // négatif : passée
}

func (d dateFin) Connue() bool    { return !d.Le.IsZero() }
func (d dateFin) Passee() bool    { return d.Connue() && d.Jours < 0 }
func (d dateFin) Proche() bool    { return d.Connue() && d.Jours >= 0 && d.Jours <= joursEcheanceProche }
func (d dateFin) ISO() string     { return d.Le.Format(time.DateOnly) }
func (d dateFin) dans(n int) bool { return d.Connue() && d.Jours >= 0 && d.Jours <= n }

// Prevue : dans les 6 mois, pas encore pressée.
func (d dateFin) Prevue() bool { return d.dans(joursEcheanceListe) }

// Depuis : jours écoulés depuis une échéance passée.
func (d dateFin) Depuis() int { return -d.Jours }

// Jour : date seule, dans la langue (les échéances n'ont pas d'heure ni de
// fuseau).
func (d dateFin) Jour(l i18n.Langue) string {
	if l == i18n.EN {
		return d.Le.Format("Jan 2, 2006")
	}
	return d.Le.Format("02/01/2006")
}

func nouvelleDateFin(le, t time.Time) dateFin {
	if le.IsZero() {
		return dateFin{}
	}
	a, m, j := t.In(fuseau.Load()).Date()
	auj := time.Date(a, m, j, 0, 0, 0, 0, time.UTC)
	return dateFin{Le: le, Jours: int(le.Sub(auj).Hours() / 24)}
}

// echeanceMachine : ce que montrent la fiche et l'inventaire.
type echeanceMachine struct {
	Machine, Site, Systeme string
	Support, Garantie      dateFin
	SupportSaisi           bool   // date saisie, sinon d'après le système
	GarantieNote           string // vendeur, numéro de contrat…
	Langue                 i18n.Langue
}

// AttentionSupport : fini ou bientôt fini. Une garantie finie n'est pas un
// problème (beaucoup de machines vivent plus longtemps) : seule sa fin
// proche est signalée.
func (e echeanceMachine) AttentionSupport() bool { return e.Support.Passee() || e.Support.Proche() }

// aPrevoir : à montrer dans la carte de l'inventaire.
func (e echeanceMachine) aPrevoir() bool {
	return e.Support.Passee() || e.Support.dans(joursEcheanceListe) || e.Garantie.dans(joursEcheanceListe)
}

// premier : jours avant la première chose à prévoir (tri).
func (e echeanceMachine) premier() int {
	n := 1 << 30
	if e.Support.Connue() {
		n = e.Support.Jours
	}
	if e.Garantie.dans(joursEcheanceListe) {
		n = min(n, e.Garantie.Jours)
	}
	return n
}

// echeances : par nom, pour toutes les machines approuvées visibles
// (nom vide) ou une seule. nil si le module est décoché. Coût : deux
// requêtes instantanées (gardées par le cache de la console) et une lecture
// de la table machines.
func (c *Console) echeances(ctx context.Context, l i18n.Langue, nom string, t time.Time) map[string]*echeanceMachine {
	if !c.echeancesActif() {
		return nil
	}
	ms, err := c.machines(ctx)
	noterLecture(ctx, err)
	out := map[string]*echeanceMachine{}
	for _, m := range ms {
		if m.Statut == "approuvee" && (nom == "" || m.Nom == nom) {
			out[m.Nom] = &echeanceMachine{Machine: m.Nom, Site: m.Site, Langue: l}
		}
	}
	filtre := ""
	if nom != "" {
		filtre = `instance=` + strconv.Quote(nom) + `,`
	}
	// Machine muette depuis plus de 2 h : ses dernières valeurs (7 jours),
	// comme l'inventaire. Avant, sa date de fin disparaissait (§ 285).
	var anciennes []machineMuette
	for _, m := range c.muettes(ctx, t) {
		if out[m.Nom] != nil && t.Sub(time.Unix(m.VuLe, 0)) > 2*time.Hour {
			anciennes = append(anciennes, m)
		}
	}
	const metriquesProxmox = `mirador_pve_vms_disque_lus_octets_total|mirador_pve_invite_info|mirador_pbs_datastore_octets`
	proxmox := map[string]bool{}
	px, _ := c.instantParc(ctx, `group by (instance) (last_over_time({`+filtre+`__name__=~"`+metriquesProxmox+`"}[2h]))`, t)
	for _, e := range append(slices.Clone(px), c.dernieresDe(ctx, anciennes, metriquesProxmox, t)...) {
		proxmox[e.Etiquettes.Get("instance")] = true
	}
	const metriquesSysteme = `node_os_info|node_uname_info`
	recents, _ := c.instantParc(ctx, `last_over_time({`+filtre+`__name__=~"`+metriquesSysteme+`"}[2h])`, t)
	systemes := append(slices.Clone(c.uneParMachine(ctx, recents, "2h:1m", t)),
		c.uneParMachine(ctx, c.dernieresDe(ctx, anciennes, metriquesSysteme, t), "7d:5m", t)...)
	for _, e := range systemes {
		et := e.Etiquettes
		x := out[et.Get("instance")]
		if x == nil {
			continue
		}
		var fin time.Time
		switch {
		case et.Get("__name__") == "node_os_info":
			if x.Systeme = et.Get("pretty_name"); x.Systeme == "" {
				x.Systeme = strings.TrimSpace(et.Get("name") + " " + et.Get("version_id"))
			}
			px := proxmox[x.Machine]
			if px && et.Get("id") == "debian" {
				x.Systeme = "Proxmox · " + x.Systeme
			}
			fin = finsupport.Linux(et.Get("id"), et.Get("version_id"), et.Get("pretty_name"), px)
		case et.Get("sysname") == "Windows":
			x.Systeme = et.Get("version")
			fin = finsupport.Windows(et.Get("release"), x.Systeme)
		default:
			continue
		}
		x.Support = nouvelleDateFin(fin, t)
	}
	saisies, err := flotte.ToutesEcheances(ctx, c.db)
	noterLecture(ctx, err)
	c.lectureIncomplete(err, "echeances")
	for n, s := range saisies {
		x := out[n]
		if x == nil {
			continue
		}
		x.GarantieNote = s.GarantieNote
		if d, err := time.Parse(time.DateOnly, s.Garantie); err == nil {
			x.Garantie = nouvelleDateFin(d, t)
		}
		if d, err := time.Parse(time.DateOnly, s.Support); err == nil {
			x.Support, x.SupportSaisi = nouvelleDateFin(d, t), true
		}
	}
	return out
}

// echeancesAPrevoir : la carte de l'inventaire, la plus pressée d'abord.
func echeancesAPrevoir(es map[string]*echeanceMachine, garder func(*echeanceMachine) bool) []*echeanceMachine {
	var out []*echeanceMachine
	for _, e := range es {
		if garder(e) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i].premier(), out[j].premier(); a != b {
			return a < b
		}
		return comparerNaturel(out[i].Machine, out[j].Machine) < 0
	})
	return out
}

// postEcheances : formulaire de la fiche machine.
func (c *Console) postEcheances(ctx context.Context, q *req, nom string) error {
	if !c.echeancesActif() {
		return errors.New("module « Garantie et fin de support » désactivé (Réglages › Fonctions)")
	}
	f := q.r.PostFormValue
	return flotte.DefinirEcheances(ctx, c.db, nom, flotte.Echeances{Garantie: f("garantie"), GarantieNote: f("garantie_note"), Support: f("support")}, q.qui(), q.t)
}

// ligneResumeEcheances : résumé de la semaine. Seulement ce qui arrive dans
// les 90 jours ou vient de finir : un support fini depuis des mois serait
// répété chaque lundi pour rien (il reste dans l'inventaire).
func (c *Console) ligneResumeEcheances(ctx context.Context, t time.Time, l i18n.Langue) string {
	var noms []string
	for _, e := range echeancesAPrevoir(c.echeances(ctx, l, "", t), func(e *echeanceMachine) bool {
		return e.Support.Connue() && e.Support.Jours >= -7 && e.Support.Jours <= joursEcheanceProche || e.Garantie.Proche()
	}) {
		var quoi []string
		if e.Support.Connue() && e.Support.Jours >= -7 && e.Support.Jours <= joursEcheanceProche {
			quoi = append(quoi, i18n.Tf(l, "support jusqu'au %s", e.Support.Jour(l)))
		}
		if e.Garantie.Proche() {
			quoi = append(quoi, i18n.Tf(l, "garantie jusqu'au %s", e.Garantie.Jour(l)))
		}
		noms = append(noms, e.Machine+" "+strings.Join(quoi, " · "))
	}
	return ligneRapport(l, "📅 Fin de support ou de garantie proche :", noms)
}
