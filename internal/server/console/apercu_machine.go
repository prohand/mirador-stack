// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
)

// Aperçu avant de renommer ou de supprimer une machine (SPEC § 278) : une
// page montre ce qui suit (ou part) tout seul et, surtout, ce qui écrit le
// nom en dur et ne change PAS : règles, tableaux, silences… Avant, on le
// découvrait après coup : règle qui ne sonne plus, silence qui ne tait plus.
//
// Lecture seule : rien n'est changé avant le bouton de confirmation, qui
// utilise les actions « renommer » et « supprimer » d'avant.

// citation : un réglage qui écrit le nom de la machine dans un filtre.
type citation struct {
	Genre, Nom, Lien string // Genre : clé du catalogue (« Règle », « Tableau de bord »…)
}

type donneesApercu struct {
	M         flotte.InfoMachine
	Supprimer bool
	Nouveau   string // renommage : nom demandé
	Refus     string // pourquoi l'action serait refusée ("" : possible)
	A         flotte.ApercuMachine
	Alertes   int // alertes en cours de la machine
	Citations []citation
	// Recherches : recherches de logs enregistrées (tous comptes) qui
	// filtrent sur ce nom ; comptées seulement, elles sont personnelles.
	// AlertesLogs : alertes sur les logs, pareil. Les deux suivent le
	// renommage (flotte.Renommer) ; à la suppression, elles restent.
	Recherches, AlertesLogs int
	Incomplet               bool // une lecture a échoué : la liste peut être incomplète
}

func (c *Console) pageApercuRenommer(q *req)  { c.pageApercu(q, false) }
func (c *Console) pageApercuSupprimer(q *req) { c.pageApercu(q, true) }

func (c *Console) pageApercu(q *req, supprimer bool) {
	ctx := q.r.Context()
	m, trouve := c.machine(q)
	if !trouve {
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Machine introuvable", "machines", nil)
		return
	}
	d := donneesApercu{M: m, Supprimer: supprimer, Nouveau: strings.TrimSpace(q.r.URL.Query().Get("nouveau"))}
	var err error
	if d.A, err = flotte.Apercu(ctx, c.db, m.Nom); err != nil {
		c.lectureIncomplete(err, "aperçu")
		d.Incomplet = true
	}
	titre := "Renommer une machine"
	if supprimer {
		titre = "Supprimer une machine"
		if d.A.SondesDepuis > 0 {
			d.Refus = accorderTexteL(q.l, q.Tf("%d sonde(s) faite(s) depuis %s : les faire depuis un autre collecteur ou les retirer d'abord (page Sondes)", d.A.SondesDepuis, m.Nom))
		}
	} else if err := flotte.VerifierNouveauNom(ctx, c.db, m.Nom, d.Nouveau); err != nil {
		// Nom refusé : la page ne montre que la raison.
		d.Refus = q.T(err.Error())
		c.rendre(q, "machine-apercu", titre, "machines", d)
		return
	}
	if c.opt.Alertes != nil {
		for _, a := range c.opt.Alertes.EnCours() {
			if a.Etat == alertes.Active && a.Machine() == m.Nom {
				d.Alertes++
			}
		}
	}
	nouveau := d.Nouveau
	if supprimer {
		nouveau = ""
	}
	if err := c.citations(ctx, &d, citeNom(m.Nom, nouveau), q.t.UnixMilli()); err != nil {
		c.lectureIncomplete(err, "aperçu")
		d.Incomplet = true
	}
	c.rendre(q, "machine-apercu", titre, "machines", d)
}

// reFiltreMachine : instance="web1", host=~"web1|web2"… dans une expression.
// La valeur est une chaîne entre guillemets, échappements compris.
var reFiltreMachine = regexp.MustCompile(`\b(?:instance|host)\s*(=~|!~|!=|=)\s*("(?:[^"\\]|\\.)*")`)

var genresFiltre = map[string]labels.MatchType{"=": labels.MatchEqual, "!=": labels.MatchNotEqual,
	"=~": labels.MatchRegexp, "!~": labels.MatchNotRegexp}

// citeNom : le texte a-t-il un filtre écrit pour cette machine ?
//   - renommage : le filtre ne donnerait plus la même réponse avec le
//     nouveau nom (« pve.* » ne gêne pas de pve1 à pve2) ;
//   - suppression (nouveau vide) : le nom y est écrit en toutes lettres
//     (« pve.* » vise un ensemble, il garde son sens).
func citeNom(nom, nouveau string) func(string) bool {
	return func(texte string) bool {
		for _, f := range reFiltreMachine.FindAllStringSubmatch(texte, -1) {
			v, err := strconv.Unquote(f[2])
			if err != nil {
				continue
			}
			m, err := labels.NewMatcher(genresFiltre[f[1]], "instance", v)
			if err != nil {
				continue
			}
			if nouveau != "" && m.Matches(nom) != m.Matches(nouveau) {
				return true
			}
			if nouveau == "" && (v == nom || slices.Contains(m.SetMatches(), nom)) {
				return true
			}
		}
		return false
	}
}

// citeJSON : une des chaînes du document (déséchappées) a un tel filtre, ou
// une clé « instance » / « host » porte exactement le nom.
func citeJSON(doc, nom string, cite func(string) bool) bool {
	var x any
	if json.Unmarshal([]byte(doc), &x) != nil {
		return cite(doc)
	}
	var voir func(any) bool
	voir = func(x any) bool {
		switch v := x.(type) {
		case string:
			return cite(v)
		case []any:
			return slices.ContainsFunc(v, voir)
		case map[string]any:
			for k, e := range v {
				if s, ok := e.(string); ok && s == nom && (k == "instance" || k == "host") {
					return true
				}
				if voir(e) {
					return true
				}
			}
		}
		return false
	}
	return voir(x)
}

// lecturesCitations : où chercher. Deux colonnes : le nom montré (et mis
// dans le lien) et le texte à lire. ?1 : maintenant (ms), pour écarter les
// silences et maintenances finis.
var lecturesCitations = []struct{ genre, lien, sql string }{
	{"Règle", "/rules/edit/", `SELECT nom, definition FROM regles WHERE ?1 > 0 ORDER BY nom`},
	{"Modèle perso", "/templates/custom/", `SELECT nom, definition FROM modeles_perso WHERE ?1 > 0 ORDER BY nom`},
	{"Tableau de bord", "/dashboards/", `SELECT nom, contenu FROM tableaux WHERE supprime = 0 AND ?1 > 0 ORDER BY nom`},
	{"Silence", "/mute", `SELECT selecteur, selecteur FROM silences WHERE annule_le = 0 AND fin > ?1 ORDER BY id`},
	{"Maintenance", "/mute", `SELECT cible, cible FROM maintenances WHERE cible LIKE '%{%' AND (recurrence != '' OR fin > ?1) ORDER BY id`},
	{"Dépendance", "/mute", `SELECT enfant, enfant FROM dependances WHERE enfant LIKE '%{%' AND ?1 > 0 ORDER BY id`},
	{"Règle de silence", "/mute", `SELECT source || ' → ' || cible, source || ' ' || cible FROM inhibitions WHERE ?1 > 0 ORDER BY id`},
}

func (c *Console) citations(ctx context.Context, d *donneesApercu, cite func(string) bool, maintenant int64) error {
	lire := func(sql string, f func(nom, texte string)) error {
		rows, err := c.db.QueryContext(ctx, sql, maintenant)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var nom, texte string
			if err := rows.Scan(&nom, &texte); err != nil {
				return err
			}
			f(nom, texte)
		}
		return rows.Err()
	}
	for _, l := range lecturesCitations {
		if err := lire(l.sql, func(nom, texte string) {
			if !citeJSON(texte, d.M.Nom, cite) {
				return
			}
			x := citation{Genre: l.genre, Nom: nom, Lien: l.lien}
			if strings.HasSuffix(l.lien, "/") {
				x.Lien += url.PathEscape(nom)
			}
			d.Citations = append(d.Citations, x)
		}); err != nil {
			return err
		}
	}
	citee := func(requete string) bool {
		v, err := url.ParseQuery(requete)
		return err == nil && (slices.Contains(v["host"], d.M.Nom) || slices.Contains(v["sans"], "host:"+d.M.Nom))
	}
	if err := lire(`SELECT nom, requete FROM alertes_logs WHERE ?1 > 0`, func(_, requete string) {
		if citee(requete) {
			d.AlertesLogs++
		}
	}); err != nil {
		return err
	}
	return lire(`SELECT nom, requete FROM recherches_logs WHERE ?1 > 0`, func(_, requete string) {
		if citee(requete) {
			d.Recherches++
		}
	})
}
