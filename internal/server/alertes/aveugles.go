// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/storage"
)

// Règles « sans mesure » (SPEC § 276) : une règle active dont les mesures
// n'arrivent plus ne peut plus sonner, et rien ne le disait (la page
// montrait « 0 alerte », comme si tout allait bien).
//
//   - mesure présente dans les dernières 24 h : la règle voit ;
//   - sinon, on remonte jour par jour (7 jours, la conservation brute) :
//     mesure trouvée → perdue depuis N jours ; rien → « aucune mesure
//     en 7 jours » (jamais reçue, ou perdue depuis plus longtemps).
//
// On ne regarde que le nom de la mesure et les filtres qui disent « d'où
// elle vient » (instance, job) : un filtre comme state="failed" est souvent
// vide quand tout va bien.
//
// Coût : aucune valeur n'est lue, seulement « existe-t-il une série ? »
// (index du stockage), à la demande et gardé 10 min.

const (
	aveugleJour  = 24 * time.Hour
	aveugleJours = 7                // jours relus en arrière
	dureeAveugle = 10 * time.Minute // résultat gardé
	delaiAveugle = 10 * time.Second // au plus pour tout le calcul
	// seriesAveugleMax : séries écartées (machine retirée, muette) avant
	// d'abandonner la recherche d'une bonne ; au-delà, « la règle voit ».
	seriesAveugleMax = 20000
)

// RegleAveugle : une règle active qui ne peut pas sonner.
type RegleAveugle struct {
	// Jours : mesures perdues depuis ce nombre de jours (1 à 7) ;
	// 0 : aucune sur les 7 derniers jours.
	Jours  int
	Manque []string // mesures absentes, triées (avec leur machine si la règle en vise une)
}

// mesuresIntermittentes : mesures d'agent absentes quand tout va bien (pas
// d'instantané, aucune VM sans sauvegarde, aucune requête refusée).
var mesuresIntermittentes = map[string]bool{
	"mirador_invite_instantane_plus_ancien_horodatage": true,
	"mirador_pve_invite_sans_sauvegarde":               true,
	"mirador_web_4xx_adresse_max":                      true,
}

// cacheAveugles : dernier résultat. mu est tenu pendant le calcul : deux
// pages ouvertes ensemble ne calculent qu'une fois.
type cacheAveugles struct {
	mu     sync.Mutex
	gen    int64 // génération des règles
	expire time.Time
	res    map[string]RegleAveugle
}

// Aveugles : règles actives sans mesure, par nom. Le résultat est partagé :
// ne pas le modifier. En cas d'erreur de lecture, rien n'est signalé.
func (m *Moteur) Aveugles(ctx context.Context) (map[string]RegleAveugle, error) {
	c := &m.aveugles
	c.mu.Lock()
	defer c.mu.Unlock()
	t := m.opt.Maintenant()
	// Copie sous le verrou du moteur, lectures sans lui. Les listes de
	// machines et de sondes sont remplacées d'un bloc, jamais modifiées.
	m.mu.Lock()
	gen := m.generation
	if c.res != nil && c.gen == gen && t.Before(c.expire) {
		m.mu.Unlock()
		return c.res, nil
	}
	exprs := make(map[string]parser.Expr, len(m.regles))
	for nom, r := range m.regles {
		exprs[nom] = r.expr
	}
	parc := &Moteur{machines: m.machines, sondes: m.sondes}
	m.mu.Unlock()

	ctx, annuler := context.WithTimeout(ctx, delaiAveugle)
	defer annuler()
	res := map[string]RegleAveugle{}
	// Jour 0 : toutes les règles ; ensuite, seulement celles qui n'ont rien.
	for jour := 0; jour <= aveugleJours && len(exprs) > 0; jour++ {
		fin := t.Add(-time.Duration(jour) * aveugleJour)
		vus := map[string]bool{}     // mesure → présente ce jour-là
		muettes := map[string]bool{} // … mais seulement sur des machines muettes
		err := func() error {
			q, err := m.opt.Donnees.Querier(fin.Add(-aveugleJour).UnixMilli(), fin.UnixMilli())
			if err != nil {
				return err
			}
			defer q.Close()
			for nom, e := range exprs {
				var manque []string
				voit, err := peutVoir(e, func(vs *parser.VectorSelector) (bool, error) {
					return m.mesurePresente(ctx, q, parc, vs, jour, t, vus, muettes, &manque)
				})
				if err != nil {
					return err
				}
				switch {
				case jour == 0 && voit:
					delete(exprs, nom)
				case jour == 0:
					sort.Strings(manque)
					res[nom] = RegleAveugle{Manque: slices.Compact(manque)}
				case voit:
					a := res[nom]
					a.Jours = jour
					res[nom] = a
					if slices.ContainsFunc(a.Manque, func(x string) bool { return muettes[x] }) {
						delete(res, nom) // machine muette : elle a déjà sa propre alerte
					}
					delete(exprs, nom)
				}
			}
			return nil
		}()
		if err != nil {
			return nil, err
		}
	}
	// Règle importée remplacée par un modèle : rien reçu = normal.
	if m.opt.Remplacees != nil {
		maps.DeleteFunc(res, func(nom string, a RegleAveugle) bool { return a.Jours == 0 && m.opt.Remplacees(nom) })
	}
	c.gen, c.expire, c.res = gen, t.Add(dureeAveugle), res
	return res, nil
}

// peutVoir : la règle a-t-elle ce qu'il lui faut ? « a or b » : l'un des
// deux ; « a and b », « a / b », « a > b » : les deux ; « a unless b » : a
// seulement ; absent() : toujours (elle guette justement l'absence).
func peutVoir(e parser.Expr, present func(*parser.VectorSelector) (bool, error)) (bool, error) {
	switch x := e.(type) {
	case *parser.VectorSelector:
		return present(x)
	case *parser.MatrixSelector:
		return peutVoir(x.VectorSelector, present)
	case *parser.SubqueryExpr:
		return peutVoir(x.Expr, present)
	case *parser.ParenExpr:
		return peutVoir(x.Expr, present)
	case *parser.UnaryExpr:
		return peutVoir(x.Expr, present)
	case *parser.StepInvariantExpr:
		return peutVoir(x.Expr, present)
	case *parser.AggregateExpr:
		return peutVoir(x.Expr, present)
	case *parser.Call:
		if x.Func.Name == "absent" || x.Func.Name == "absent_over_time" {
			return true, nil
		}
		for _, a := range x.Args {
			if ok, err := peutVoir(a, present); err != nil || !ok {
				return ok, err
			}
		}
	case *parser.BinaryExpr:
		g, err := peutVoir(x.LHS, present)
		if err != nil || x.Op == parser.LUNLESS || (g && x.Op == parser.LOR) {
			return g, err
		}
		d, err := peutVoir(x.RHS, present)
		if x.Op == parser.LOR {
			return d, err // la gauche manque
		}
		return g && d, err
	}
	return true, nil // nombre, texte, time()
}

// mesurePresente : une série de cette mesure existe-t-elle dans q ? Les
// machines et sondes qui n'existent plus ne comptent pas. Pour les jours
// passés, une mesure vue seulement sur des machines muettes est notée dans
// muettes : leur silence a déjà sa propre alerte.
func (m *Moteur) mesurePresente(ctx context.Context, q storage.Querier, parc *Moteur, vs *parser.VectorSelector, jour int, t time.Time, vus, muettes map[string]bool, manque *[]string) (bool, error) {
	var filtres []*labels.Matcher
	nom, nomme := "", false
	var origine []string
	for _, f := range vs.LabelMatchers {
		switch f.Name {
		case model.MetricNameLabel:
			if f.Type == labels.MatchEqual && (mesuresIntermittentes[f.Value] || m.opt.MesureServeur != nil && m.opt.MesureServeur(f.Value)) {
				return true, nil
			}
			filtres, nomme = append(filtres, f), true
			if nom = f.Value; f.Type != labels.MatchEqual {
				origine = append(origine, f.String())
				nom = ""
			}
		case "instance", "job":
			if !f.Matches("") { // instance!="x" ne dit pas d'où vient la mesure
				filtres = append(filtres, f)
				origine = append(origine, f.String())
			}
		}
	}
	if !nomme {
		return true, nil // sélecteur sans nom : on ne sait pas dire
	}
	texte := nom // affiché tel quel : mesure{instance="web1"}
	if len(origine) > 0 {
		texte += "{" + strings.Join(origine, ",") + "}"
	}
	present, connu := vus[texte]
	if !connu {
		var err error
		if present, muettes[texte], err = m.serieExiste(ctx, q, parc, filtres, jour, t); err != nil {
			return false, err
		}
		vus[texte] = present
	}
	if !present {
		*manque = append(*manque, texte)
	}
	return present, nil
}

func (m *Moteur) serieExiste(ctx context.Context, q storage.Querier, parc *Moteur, filtres []*labels.Matcher, jour int, t time.Time) (present, muettes bool, err error) {
	// Func « series » : le stockage ne prépare pas la lecture des valeurs.
	// Début et fin obligatoires : un bloc couvre souvent plusieurs jours.
	fin := t.Add(-time.Duration(jour) * aveugleJour)
	set := q.Select(ctx, false, &storage.SelectHints{Start: fin.Add(-aveugleJour).UnixMilli(), End: fin.UnixMilli(), Func: "series"}, filtres...)
	for n := 0; set.Next(); n++ {
		etq := set.At().Labels()
		if n >= seriesAveugleMax {
			return true, false, nil
		}
		if parc.retiree(etq) {
			continue
		}
		if jour > 0 {
			if _, muette := m.muette(etq.Get("instance"), t); muette {
				muettes = true
				continue
			}
		}
		return true, false, nil
	}
	return muettes, muettes, set.Err()
}
