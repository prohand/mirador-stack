// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Comptes limités à un site ou à un groupe (SPEC § 176).
//
// Le périmètre du compte voyage avec la requête (contexte) jusqu'aux points
// de passage uniques des données :
//   - liste des machines (Console.machines) : une machine hors périmètre
//     n'existe pas (404) ;
//   - métriques : chaque lecture du stockage reçoit un filtre « instance »
//     (querierNoms), quelle que soit l'expression PromQL ;
//   - logs : filtre « host » ajouté à toute recherche (chercherLogs) ;
//   - alertes : filtrées par machine (pages Alertes, fiche d'une alerte).
// Sûr par défaut : une page qui n'est pas déclarée « limite » (c.limite)
// est refusée à un compte limité, même si elle est ouverte au rôle lecture.

type clePerimetre struct{}

// perimetreReq : périmètre d'une requête d'un compte limité.
type perimetreReq struct {
	p        auth.Perimetre
	machines map[string]bool // noms actuels des machines du périmètre
	noms     []string        // les mêmes, triés
	// coupures : nom → date de suppression d'une ancienne machine (ms) ; ce
	// qui a été gardé sous ce nom avant n'est pas montré (SPEC § 316).
	coupures map[string]int64
	// anciens : anciens noms de ces machines. Une alerte passée garde le nom
	// du moment ; elle reste visible après un renommage (revue du 02/01).
	anciens map[string]bool
}

// perimetreDe : périmètre de la requête, nil = tout le parc.
func perimetreDe(ctx context.Context) *perimetreReq {
	p, _ := ctx.Value(clePerimetre{}).(*perimetreReq)
	return p
}

// avecPerimetre : contexte d'une requête d'un compte limité.
func avecPerimetre(ctx context.Context, p *perimetreReq) context.Context {
	return context.WithValue(ctx, clePerimetre{}, p)
}

// nouveauPerimetre : machines du périmètre, d'après leur site ou leur groupe
// actuel (une machine déplacée sort du périmètre tout de suite). Une demande
// d'enrôlement en attente ou refusée n'en fait pas partie : son nom a été
// choisi par la machine, pas par l'admin.
func nouveauPerimetre(p auth.Perimetre, ms []flotte.InfoMachine, coupures map[string]int64) *perimetreReq {
	pr := &perimetreReq{p: p, machines: map[string]bool{}, coupures: coupures}
	for _, m := range ms {
		if m.Statut != "en_attente" && m.Statut != "refusee" && p.Contient(m.Site, m.Groupe) {
			pr.machines[m.Nom] = true
			pr.noms = append(pr.noms, m.Nom)
		}
	}
	slices.Sort(pr.noms)
	return pr
}

// avecAnciens ajoute les anciens noms des machines du périmètre. Un nom porté
// aujourd'hui par une machine du parc n'est jamais repris ici : il désigne
// cette machine-là, pas celle qui s'appelait ainsi avant.
func (p *perimetreReq) avecAnciens(anciens map[string]string, ms []flotte.InfoMachine) *perimetreReq {
	p.anciens = map[string]bool{}
	for vieux, actuel := range anciens {
		if p.machines[actuel] && !slices.ContainsFunc(ms, func(m flotte.InfoMachine) bool { return m.Nom == vieux }) {
			p.anciens[vieux] = true
		}
	}
	return p
}

// nomsHistorique : noms sous lesquels chercher les alertes passées (jamais nil).
func (p *perimetreReq) nomsHistorique() []string {
	out := make([]string, 0, len(p.noms)+len(p.anciens)) // vide : aucune alerte ; nil les montrerait toutes
	return append(slices.AppendSeq(out, maps.Keys(p.anciens)), p.noms...)
}

// voit : la machine (nom actuel) est-elle dans le périmètre ? Toujours vrai
// sans périmètre.
func (p *perimetreReq) voit(machine string) bool {
	return p == nil || p.machines[machine]
}

// perimetreDuCompte : périmètre d'un compte limité, relu en base.
func (c *Console) perimetreDuCompte(ctx context.Context, p auth.Perimetre) (*perimetreReq, error) {
	ms, err := flotte.ListerMachines(ctx, c.db)
	if err != nil {
		return nil, err
	}
	coupures, err := flotte.CoupuresNoms(ctx, c.db)
	if err != nil {
		return nil, err
	}
	return nouveauPerimetre(p, ms, coupures).avecAnciens(c.anciensNoms(), ms), nil
}

// voitAlerte : alerte d'une machine du périmètre (nom actuel ou ancien), et
// pas celle d'une ancienne machine supprimée qui portait ce nom.
func (p *perimetreReq) voitAlerte(a *alertes.Alerte) bool {
	if p == nil {
		return true
	}
	m := a.Machine()
	return (p.machines[m] || p.anciens[m]) && a.Debut.UnixMilli() >= p.coupures[m]
}

// coupuresVues : dates de suppression des noms du périmètre (nil : aucune).
func (p *perimetreReq) coupuresVues() map[string]int64 {
	if p == nil || len(p.coupures) == 0 {
		return nil
	}
	return p.coupures
}

// depuisVisible : début de période, jamais avant la suppression d'une machine
// du même nom (SPEC § 435) : son passé n'est pas celui de la nouvelle.
func (p *perimetreReq) depuisVisible(nom string, debut time.Time) time.Time {
	if c := p.coupuresVues()[nom]; c > debut.UnixMilli() {
		return time.UnixMilli(c)
	}
	return debut
}

// texteCollecteur : nom du collecteur s'il est dans le périmètre, sinon un
// texte neutre.
func (p *perimetreReq) texteCollecteur(l i18n.Langue, nom string) string {
	if nom == "" || p.voit(nom) {
		return nom
	}
	return i18n.T(l, "un collecteur")
}

// texteFaiteDepuis : « serveur », ou le collecteur qui fait la sonde.
func (p *perimetreReq) texteFaiteDepuis(l i18n.Langue, nom string) string {
	if nom == essais.ServeurLocal {
		return nom
	}
	return p.texteCollecteur(l, nom)
}

// voitIncident : toutes les alertes de l'incident touchent une machine du
// périmètre (une alerte sans machine, sonde ou service seuls, n'en fait
// pas partie). Toujours vrai sans périmètre.
func (p *perimetreReq) voitIncident(inc *incident) bool {
	if p == nil {
		return true
	}
	for _, a := range inc.Alertes {
		if a.Machine == "" || !p.voit(a.Machine) {
			return false
		}
	}
	return true
}

// cle : préfixe des caches partagés entre comptes (résultat différent selon
// le périmètre) ; vide sans périmètre.
func (p *perimetreReq) cle() string {
	if p == nil {
		return ""
	}
	cle := "perimetre:" + strings.Join(p.noms, ",")
	for _, n := range p.noms {
		if le := p.coupures[n]; le > 0 { // machine recréée sous le même nom
			cle += "|" + strconv.FormatInt(le, 10)
		}
	}
	return cle + "\x00"
}

// matcherNoms : filtre « instance » sur des noms STOCKÉS : ceux du
// périmètre, plus leurs anciens noms (machines renommées). vide = aucune
// série possible.
func (p *perimetreReq) matcherNoms(anciens map[string]string) (m *labels.Matcher, vide bool, err error) {
	var noms []string
	for _, n := range p.noms {
		noms = append(noms, regexp.QuoteMeta(n))
	}
	for vieux, actuel := range anciens {
		if p.machines[actuel] {
			noms = append(noms, regexp.QuoteMeta(vieux))
		}
	}
	if len(noms) == 0 {
		return nil, true, nil
	}
	slices.Sort(noms)
	m, err = labels.NewMatcher(labels.MatchRegexp, etiquetteNom, strings.Join(noms, "|"))
	return m, false, err
}

// filtrerMachines : machines visibles par la requête.
func filtrerMachines(ctx context.Context, ms []flotte.InfoMachine) []flotte.InfoMachine {
	p := perimetreDe(ctx)
	if p == nil {
		return ms
	}
	out := make([]flotte.InfoMachine, 0, len(p.noms))
	for _, m := range ms {
		if p.voit(m.Nom) {
			out = append(out, m)
		}
	}
	return out
}

// sansPerimetre : contexte sans le périmètre, pour un calcul partagé entre
// comptes (cache commun) dont le résultat est filtré ensuite par
// filtrerParMachine. À n'utiliser que dans ce cas.
func sansPerimetre(ctx context.Context) context.Context {
	return context.WithValue(ctx, clePerimetre{}, (*perimetreReq)(nil))
}

// filtrerParMachine : table « nom de machine → valeur » réduite au périmètre
// de la requête (la même table sans périmètre).
func filtrerParMachine[V any](ctx context.Context, t map[string]V) map[string]V {
	p := perimetreDe(ctx)
	if p == nil {
		return t
	}
	out := make(map[string]V, len(p.noms))
	for k, v := range t {
		if p.voit(k) {
			out[k] = v
		}
	}
	return out
}

// filtrerAlertes : alertes en cours des machines du périmètre (toutes sans
// périmètre).
func filtrerAlertes(ctx context.Context, rs []resumeAlerte) []resumeAlerte {
	p := perimetreDe(ctx)
	if p == nil {
		return rs
	}
	var out []resumeAlerte
	for _, r := range rs {
		if p.voit(r.Machine) {
			r.Sourdine = p.sourdinePermise(r.Sourdine) // pas le nom d'une autre machine (§ 285)
			out = append(out, r)
		}
	}
	return out
}
