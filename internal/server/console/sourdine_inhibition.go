// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// Inhibition sans PromQL (SPEC § 216) : « quand l'alerte A est active,
// taire telles alertes de la même machine ». Le serveur fabrique les
// sélecteurs ; le mode avancé garde la saisie libre.

// inhibSimple : inhibition écrite avec des listes.
type inhibSimple struct {
	Source   string          // règle qui fait taire les autres
	Regle    string          // règle visée ("" : toutes les autres alertes)
	Gravites map[string]bool // gravités visées (aucune : toutes)
	Egales   map[string]bool // étiquettes proposées en cases (instance, site)
	Autres   string          // autres étiquettes égales, séparées par des virgules
}

// gravitesInhib, egalesInhib : cases du formulaire.
var (
	gravitesInhib = []string{"critical", "warning", "info"}
	egalesInhib   = []string{"instance", "site"}
)

// inhibNeuve : valeurs du formulaire vide (même machine).
func inhibNeuve() inhibSimple {
	return inhibSimple{Gravites: map[string]bool{}, Egales: map[string]bool{"instance": true}}
}

// lireInhibSimple : listes envoyées par le formulaire.
func lireInhibSimple(vals url.Values) inhibSimple {
	s := inhibSimple{Source: strings.TrimSpace(vals.Get("i_source")), Regle: strings.TrimSpace(vals.Get("i_regle")),
		Autres: strings.TrimSpace(vals.Get("i_autres")), Gravites: map[string]bool{}, Egales: map[string]bool{}}
	for _, g := range vals["i_grav"] {
		s.Gravites[g] = true
	}
	for _, e := range vals["i_egales"] {
		s.Egales[e] = true
	}
	return s
}

// selecteurs : source, cible et étiquettes égales fabriquées.
func (s inhibSimple) selecteurs() (source, cible string, egales []string, err error) {
	if s.Source == "" {
		return "", "", nil, errors.New("règle de silence : choisir l'alerte qui fait taire les autres")
	}
	source = `{alertname="` + echapperPromQL(s.Source) + `"}`
	var parts []string
	if s.Regle != "" {
		if s.Regle == s.Source {
			return "", "", nil, errors.New("règle de silence : une alerte ne se fait pas taire elle-même")
		}
		parts = append(parts, `alertname="`+echapperPromQL(s.Regle)+`"`)
	} else {
		// Toutes les autres alertes : au moins un filtre précis (LireSelecteur
		// refuse un sélecteur qui viserait tout).
		parts = append(parts, `alertname=~".+"`, `alertname!="`+echapperPromQL(s.Source)+`"`)
	}
	var gs []string
	for _, g := range gravitesInhib {
		if s.Gravites[g] {
			gs = append(gs, g)
		}
	}
	for g := range s.Gravites {
		if !slices.Contains(gravitesInhib, g) {
			return "", "", nil, fmt.Errorf("gravité inconnue : %s", g)
		}
	}
	switch len(gs) {
	case 1:
		parts = append(parts, `severity="`+gs[0]+`"`)
	case 2:
		parts = append(parts, `severity=~"`+strings.Join(gs, "|")+`"`)
	}
	cible = "{" + strings.Join(parts, ", ") + "}"
	for _, e := range egalesInhib {
		if s.Egales[e] {
			egales = append(egales, e)
		}
	}
	for _, e := range strings.Split(s.Autres, ",") {
		if e = strings.TrimSpace(e); e == "" || slices.Contains(egales, e) {
			continue
		}
		if !reNomEtiquette.MatchString(e) {
			return "", "", nil, fmt.Errorf("étiquette égale %q : lettres, chiffres et _", e)
		}
		egales = append(egales, e)
	}
	return source, cible, egales, nil
}

// lireInhibition : source, cible et étiquettes égales envoyées (mode
// listes : fabriquées ; avancé : les champs tels quels).
func lireInhibition(vals url.Values) (source, cible string, egales []string, err error) {
	if strings.TrimSpace(vals.Get("mode_cible")) == "simple" {
		return lireInhibSimple(vals).selecteurs()
	}
	for _, e := range strings.Split(vals.Get("egales"), ",") {
		if e = strings.TrimSpace(e); e != "" {
			egales = append(egales, e)
		}
	}
	return strings.TrimSpace(vals.Get("source")), strings.TrimSpace(vals.Get("cible")), egales, nil
}

// decomposerInhibition : relit une inhibition dans les listes ; ok = false
// si elle ne s'y écrit pas (mode avancé).
func decomposerInhibition(source, cible string, egales []string) (inhibSimple, bool) {
	s := inhibNeuve()
	s.Egales = map[string]bool{}
	fs, err := notif.LireSelecteur(source)
	if err != nil || len(fs) != 1 || fs[0].Name != "alertname" || fs[0].Type != labels.MatchEqual {
		return s, false
	}
	s.Source = fs[0].Value
	fc, err := notif.LireSelecteur(cible)
	if err != nil {
		return s, false
	}
	toutes, sauf := false, false
	for _, m := range fc {
		switch {
		case m.Name == "alertname" && m.Type == labels.MatchEqual && s.Regle == "":
			s.Regle = m.Value
		case m.Name == "alertname" && m.Type == labels.MatchRegexp && m.Value == ".+":
			toutes = true
		case m.Name == "alertname" && m.Type == labels.MatchNotEqual && m.Value == s.Source:
			sauf = true
		case m.Name == "severity" && m.Type == labels.MatchEqual && slices.Contains(gravitesInhib, m.Value) && len(s.Gravites) == 0:
			s.Gravites[m.Value] = true
		case m.Name == "severity" && m.Type == labels.MatchRegexp && len(s.Gravites) == 0:
			for _, g := range strings.Split(m.Value, "|") {
				if !slices.Contains(gravitesInhib, g) {
					return s, false
				}
				s.Gravites[g] = true
			}
		default:
			return s, false
		}
	}
	// Soit une règle précise, soit « toutes les autres » (les deux filtres).
	if (s.Regle != "") == (toutes || sauf) || toutes != sauf {
		return s, false
	}
	var autres []string
	for _, e := range egales {
		if slices.Contains(egalesInhib, e) {
			s.Egales[e] = true
		} else {
			autres = append(autres, e)
		}
	}
	s.Autres = strings.Join(autres, ", ")
	return s, true
}

// apercuInhibition : alertes en cours qui seraient tues (GET
// /mute/preview?pour=inhibition) ; renvoie aussi les sélecteurs fabriqués
// (recopiés dans le mode avancé par le script).
func (c *Console) apercuInhibition(q *req, v url.Values) {
	var rep reponseApercu
	source, cible, egales, err := lireInhibition(v)
	if err == nil && (source == "" || cible == "") {
		err = errCibleVide
	}
	if err == nil {
		rep.Source, rep.Cible, rep.Egales = source, cible, strings.Join(egales, ", ")
		var actives []alertes.Alerte
		if c.opt.Alertes != nil {
			actives = c.opt.Alertes.EnCours()
		}
		var n int
		var tues []alertes.Alerte
		var sites map[string]string
		if sites, err = notif.SitesMachines(q.r.Context(), c.db); err == nil {
			n, tues, err = notif.ViserInhibition(source, cible, egales, actives, sites)
		}
		if err == nil {
			switch {
			case n == 0:
				rep.Texte = q.T("Alerte source pas en cours : rien n'est tu pour l'instant (la règle de silence vaudra quand elle se déclenchera).")
			case len(tues) == 0:
				rep.Texte = q.Tf("%d alerte(s) source en cours ; aucune alerte visée n'est tue.", n)
			default:
				rep.Texte = q.Tf("%d alerte(s) source en cours ; %d alerte(s) seraient tues :", n, len(tues))
			}
			rep.Texte = accorderTexteL(q.l, rep.Texte)
			for i, a := range tues {
				if i == apercuMax {
					rep.Plus = q.Tf("+ %d autres", len(tues)-apercuMax)
					break
				}
				t := a.Regle
				if m := a.Machine(); m != "" {
					t += " — " + m
				}
				rep.Alertes = append(rep.Alertes, alerteApercu{Lien: "/alerts/" + strconv.FormatInt(a.ID, 10), Texte: t})
			}
		}
	}
	switch {
	case errors.Is(err, errCibleVide):
		rep = reponseApercu{Texte: q.T("Choisir l'alerte qui fait taire les autres : les alertes en cours concernées s'afficheront ici.")}
	case err != nil:
		rep = reponseApercu{Erreur: i18n.Message(q.l, err.Error())}
	}
	q.w.Header().Set("Content-Type", "application/json; charset=utf-8")
	q.w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(q.w).Encode(rep)
}
