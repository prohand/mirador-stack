// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html/template"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Page « Consommation électrique » (SPEC § 433) : watts des onduleurs (NAS
// Synology en SNMP, nut_exporter, carte réseau) et des cartes de gestion (iDRAC, iLO…),
// kilowattheures et coût par mois. Rien de neuf n'est mesuré : la page lit les
// séries déjà gardées.
//
// Un serveur branché derrière un onduleur serait compté deux fois : dès qu'un
// onduleur est là, les cartes de gestion sont montrées mais pas ajoutées au
// total, sauf choix contraire.

const (
	cheminEnergie     = "/energy"
	cleReglageEnergie = "energie"
	maxSourcesEnergie = 50
	heuresParMois     = 24 * 365.0 / 12

	seriesWatts   = "upsInfoRealPowerValue|network_ups_tools_ups_realpower|mirador_onduleur_watts|mirador_bmc_puissance_watts"
	seriesCharge  = "upsInfoLoadValue|network_ups_tools_ups_load|mirador_onduleur_charge_pct"
	seriesNominal = "upsInfoRealPowerNominal|network_ups_tools_ups_realpower_nominal|mirador_onduleur_watts_max"
	seriesEnergie = seriesWatts + "|" + seriesCharge
)

// reglageEnergie : table reglages, clé « energie ».
type reglageEnergie struct {
	Prix    float64                         `json:"prix,omitempty"` // d'un kWh
	Devise  string                          `json:"devise,omitempty"`
	Sources map[string]reglageSourceEnergie `json:"sources,omitempty"`
}

type reglageSourceEnergie struct {
	Nominal float64 `json:"nominal,omitempty"` // watts à pleine charge
	Compte  string  `json:"compte,omitempty"`  // oui, non ; vide : choix de mirador
}

type sourceEnergie struct {
	Cle, Machine, Nom   string
	Onduleur            bool
	Watts, Jour, Mois   float64 // maintenant, moyenne 24 h, moyenne 30 jours ; -1 : inconnu
	Charge              float64 // % de l'onduleur, -1 : inconnue
	Nominal, NominalLu  float64
	Compte              bool
	Reglage             reglageSourceEnergie
	serieW, serieC      string
	ParMois, CoutMois   float64 // kWh, prix
	Part                float64 // du total compté, %
	SansNominal, Muette bool
}

type vueEnergie struct {
	Desactive        bool // case décochée dans Réglages › Fonctions
	Sources          []sourceEnergie
	Reglage          reglageEnergie
	PrixTexte        string
	Total, TotalJour float64 // watts
	ParMois, ParAn   float64 // kWh
	CoutMois, CoutAn float64
	NbComptes        int
	NonComptes       bool // une carte de gestion n'est pas ajoutée
	Muets, SansJour  int  // comptés, mais sans valeur maintenant, ou depuis 24 h
	Courbe           template.HTML
	Mini, Maxi       float64
	Depuis           time.Time // début de la courbe, si ce n'est pas 30 jours
	Incomplet        bool
}

// PuissanceAbsente : un onduleur attend sa puissance ; les réglages, repliés
// d'office, restent ouverts (SPEC § 568).
func (v vueEnergie) PuissanceAbsente() bool {
	return slices.ContainsFunc(v.Sources, func(s sourceEnergie) bool { return s.SansNominal })
}

func cleEnergie(serie string, et labels.Labels) (cle, nom string, onduleur bool) {
	m := et.Get("instance")
	switch {
	case serie == "mirador_bmc_puissance_watts":
		return "bmc|" + m, "", false
	case strings.HasPrefix(serie, "network_ups_tools_"):
		nom = et.Get("ups")
	}
	return "ups|" + m + "|" + nom, nom, true
}

func (c *Console) lireReglageEnergie(ctx context.Context) (r reglageEnergie, err error) {
	var v string
	err = c.db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleReglageEnergie).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	} else if err == nil {
		err = json.Unmarshal([]byte(v), &r)
	}
	if r.Devise == "" {
		r.Devise = "€"
	}
	return r, err
}

// cleModuleEnergie : case « Consommation électrique » de Réglages › Fonctions.
const cleModuleEnergie = "energie"

func (c *Console) energieActif() bool { return !c.modulesCaches()[cleModuleEnergie] }

// noterEnergie : l'entrée du menu n'est montrée que si quelque chose est mesuré.
func (c *Console) noterEnergie(ctx context.Context, t time.Time) {
	if !c.energieActif() || t.Unix()-c.energieLe.Load() < 300 {
		return
	}
	if l, err := c.instantParc(ctx, `count(last_over_time({__name__=~"`+seriesEnergie+`"}[24h]))`, t); err == nil {
		c.energieVue.Store(len(l) > 0)
		c.energieLe.Store(t.Unix())
	}
}

// pointsEnergie : dernière valeur d'une série. 20 min : un appareil peut être
// relevé toutes les 15 min (SPEC § 468), et les 5 min d'usage le faisaient
// passer pour muet entre deux relevés.
func pointsEnergie(serie string) string { return `last_over_time(` + serie + `[20m])` }

func (c *Console) lireEnergie(ctx context.Context, r reglageEnergie, t time.Time) []sourceEnergie {
	lire := func(expr string) []alertes.Echantillon {
		ech, err := c.instantParc(ctx, expr, t)
		if err != nil && !errors.Is(err, errSansMetriques) {
			c.lectureRatee(ctx, "consommation électrique", err)
		}
		return slices.DeleteFunc(ech, func(e alertes.Echantillon) bool {
			return math.IsNaN(e.Valeur) || math.IsInf(e.Valeur, 0) || e.Valeur < 0
		})
	}
	par := map[string]*sourceEnergie{}
	anciens := c.anciensNoms()
	noms := map[string]bool{}
	aZero := map[string][]*sourceEnergie{} // série de watts → sources dont la dernière valeur est 0
	for _, e := range lire(`last_over_time({__name__=~"` + seriesEnergie + "|" + seriesNominal + `"}[24h])`) {
		cle, nom, onduleur := cleEnergie(e.Etiquettes.Get("__name__"), e.Etiquettes)
		m, serie := e.Etiquettes.Get("instance"), e.Etiquettes.Get("__name__")
		s := par[cle]
		if s == nil {
			if m == "" || anciens[m] != "" || len(par) >= maxSourcesEnergie {
				continue
			}
			s = &sourceEnergie{Cle: cle, Machine: m, Nom: nom, Onduleur: onduleur, Watts: -1, Jour: -1, Mois: -1, Charge: -1, Muette: true, Reglage: r.Sources[cle]}
			par[cle] = s
		}
		switch {
		case strings.Contains("|"+seriesNominal+"|", "|"+serie+"|"):
			s.NominalLu = e.Valeur
		case strings.Contains("|"+seriesCharge+"|", "|"+serie+"|"):
			s.serieC = serie
			noms[serie] = true
		case e.Valeur > 0:
			s.serieW = serie
			noms[serie] = true
		default:
			aZero[serie] = append(aZero[serie], s)
		}
	}
	// 0 W maintenant : serveur éteint (il garde son mois), ou onduleur qui
	// répond toujours 0 (SPEC § 468). Demandé seulement dans ce cas.
	for serie, l := range aZero {
		for _, e := range lire(`max_over_time(` + pointsEnergie(serie) + `[30d:10m]) > 0`) {
			cle, _, _ := cleEnergie(serie, e.Etiquettes)
			if s := par[cle]; s != nil && s.serieW == "" && slices.Contains(l, s) {
				s.serieW = serie
				noms[serie] = true
			}
		}
	}
	for _, s := range par {
		s.Nominal = cmp.Or(s.Reglage.Nominal, s.NominalLu)
		if s.serieC != "" && (s.Reglage.Nominal > 0 || s.serieW == "") {
			s.serieW = "" // watts réglés à la main, ou jamais donnés : calculés avec la charge
		}
		s.SansNominal = s.serieW == "" && s.Nominal == 0
	}
	// Moyennes sur des points espacés de 10 min : une valeur qui ne bouge pas
	// est gardée moins souvent, une moyenne simple en serait faussée.
	for serie := range noms {
		for _, x := range []struct {
			expr string
			dans func(s *sourceEnergie) *float64
		}{
			{pointsEnergie(serie), func(s *sourceEnergie) *float64 { return &s.Watts }},
			{`avg_over_time(` + pointsEnergie(serie) + `[1d:10m])`, func(s *sourceEnergie) *float64 { return &s.Jour }},
			{`avg_over_time(` + pointsEnergie(serie) + `[30d:10m])`, func(s *sourceEnergie) *float64 { return &s.Mois }},
		} {
			for _, e := range lire(x.expr) {
				cle, _, _ := cleEnergie(serie, e.Etiquettes)
				s := par[cle]
				if s == nil {
					continue
				}
				if serie == s.serieC && x.expr == pointsEnergie(serie) {
					s.Charge, s.Muette = e.Valeur, false
				}
				if w, ok := s.enWatts(serie, e.Valeur); ok {
					*x.dans(s) = w
				}
				if x.expr == pointsEnergie(serie) {
					s.Muette = false
				}
			}
		}
	}
	l := make([]sourceEnergie, 0, len(par))
	onduleurs := false
	for _, s := range par {
		if s.serieW == "" && s.serieC == "" {
			continue // seulement la puissance maximale : rien de mesuré
		}
		onduleurs = onduleurs || (s.Onduleur && s.Mois >= 0)
		l = append(l, *s)
	}
	for i := range l {
		s := &l[i]
		s.Compte = s.Mois >= 0 && (s.Reglage.Compte == "oui" || (s.Reglage.Compte == "" && (s.Onduleur || !onduleurs)))
		if s.Mois >= 0 {
			s.ParMois = s.Mois * heuresParMois / 1000
			s.CoutMois = s.ParMois * r.Prix
		}
	}
	slices.SortFunc(l, func(a, b sourceEnergie) int {
		return cmp.Or(-cmp.Compare(b2i(a.Onduleur), b2i(b.Onduleur)), -cmp.Compare(a.Mois, b.Mois), cmp.Compare(a.Cle, b.Cle))
	})
	return l
}

// enWatts : valeur d'une série de cette source, en watts ; faux si ce n'est
// pas la série retenue.
func (s *sourceEnergie) enWatts(serie string, v float64) (float64, bool) {
	if s.serieW != "" {
		return v, serie == s.serieW
	}
	return v / 100 * s.Nominal, serie == s.serieC && s.Nominal > 0
}

func (c *Console) pageEnergie(q *req) {
	if !c.energieActif() { // rien n'est calculé
		c.rendreCode(q, http.StatusNotFound, "energie", "Consommation électrique", "energie", vueEnergie{Desactive: true})
		return
	}
	ctx, lectures := suivreLectures(q.r.Context())
	r, err := c.lireReglageEnergie(ctx)
	if err != nil {
		c.journal.Error("réglages de la consommation électrique", "erreur", err)
		http.Error(q.w, q.T("erreur interne"), http.StatusInternalServerError)
		return
	}
	v := vueEnergie{Reglage: r, Sources: c.lireEnergie(ctx, r, q.t)}
	if r.Prix > 0 {
		v.PrixTexte = virgule(strconv.FormatFloat(r.Prix, 'f', -1, 64))
	}
	for _, s := range v.Sources {
		if !s.Compte {
			v.NonComptes = v.NonComptes || (!s.Onduleur && s.Mois >= 0)
			continue
		}
		v.NbComptes++
		if s.Watts < 0 {
			v.Muets++
		}
		if s.Jour < 0 {
			v.SansJour++
		}
		v.Total += max(s.Watts, 0)
		v.TotalJour += max(s.Jour, 0)
		v.ParMois += s.ParMois
	}
	v.CoutMois = v.ParMois * r.Prix
	v.ParAn, v.CoutAn = v.ParMois*12, v.CoutMois*12
	for i := range v.Sources {
		if s := &v.Sources[i]; s.Compte && v.ParMois > 0 {
			s.Part = s.ParMois / v.ParMois * 100
		}
	}
	c.courbeEnergie(ctx, q, &v)
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "energie", "Consommation électrique", "energie", v)
}

// courbeEnergie : total des sources comptées sur 30 jours, un point toutes les
// quatre heures.
func (c *Console) courbeEnergie(ctx context.Context, q *req, v *vueEnergie) {
	if v.NbComptes == 0 || c.lecteur == nil {
		return
	}
	const pas = 4 * time.Hour
	debut := q.t.Add(-30 * 24 * time.Hour)
	total := map[int64]float64{}
	series := map[string]bool{}
	par := map[string]*sourceEnergie{}
	for i := range v.Sources {
		if s := &v.Sources[i]; s.Compte {
			par[s.Cle] = s
			series[cmp.Or(s.serieW, s.serieC)] = true
		}
	}
	for serie := range series {
		cs, _, err := c.lecteur.PlageParc(ctx, `avg_over_time(`+pointsEnergie(serie)+`[4h:10m])`, debut, q.t, pas)
		if err != nil {
			c.lectureRatee(ctx, "consommation électrique", err)
			return
		}
		for _, cb := range cs {
			cle, _, _ := cleEnergie(serie, cb.Etiquettes)
			s := par[cle]
			if s == nil {
				continue
			}
			for i, x := range cb.V {
				if w, ok := s.enWatts(serie, x); ok && !math.IsNaN(w) && !math.IsInf(w, 0) {
					total[cb.T[i]] += w
				}
			}
		}
	}
	if len(total) < 3 {
		return
	}
	var ts []int64
	for t := range total {
		ts = append(ts, t)
	}
	slices.Sort(ts)
	vs := make([]float64, len(ts))
	for i, t := range ts {
		vs[i] = total[t]
	}
	// Mesurée depuis peu : la courbe commence à la première valeur.
	if premier := time.UnixMilli(ts[0]); premier.After(debut.Add(24 * time.Hour)) {
		debut, v.Depuis = premier, premier
	}
	v.Mini, v.Maxi = slices.Min(vs), slices.Max(vs)
	v.Courbe = svgCourbeEchelleL(q.l, ts, vs, debut, q.t, 0, false, "", 600, 90, true)
}

func (c *Console) postEnergie(q *req) {
	if !c.energieActif() {
		c.fonctionAbsente(q, "energie")
		return
	}
	f := champs{q}
	r := reglageEnergie{Devise: strings.TrimSpace(f.texte("devise")), Sources: map[string]reglageSourceEnergie{}}
	ancien, err := c.lireReglageEnergie(q.r.Context())
	if err != nil {
		c.retour(q, cheminEnergie, err, "")
		return
	}
	nombre := func(s string, maxi float64) (float64, error) {
		s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
		if s == "" {
			return 0, nil
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || !(v >= 0 && v <= maxi) { // NaN compris
			return 0, errors.New("nombre invalide")
		}
		return v, nil
	}
	if r.Prix, err = nombre(f.texte("prix"), 1000); err != nil {
		c.retour(q, cheminEnergie, errors.New("prix du kWh invalide : un nombre comme 0,25"), "")
		return
	}
	if utf8.RuneCountInString(r.Devise) > 4 || strings.ContainsAny(r.Devise, "0123456789<>") {
		c.retour(q, cheminEnergie, errors.New("monnaie : 4 caractères au plus"), "")
		return
	}
	// Une source muette ce jour-là garde ses réglages.
	for cle, x := range ancien.Sources {
		r.Sources[cle] = x
	}
	for _, s := range c.lireEnergie(q.r.Context(), ancien, q.t) {
		var x reglageSourceEnergie
		if s.Onduleur {
			if x.Nominal, err = nombre(f.texte("nominal:"+s.Cle), 1e6); err != nil {
				c.retour(q, cheminEnergie, errors.New("puissance maximale invalide : des watts, comme 330"), "")
				return
			}
		}
		if v := f.texte("compte:" + s.Cle); v == "oui" || v == "non" {
			x.Compte = v
		}
		delete(r.Sources, s.Cle)
		if x != (reglageSourceEnergie{}) && len(r.Sources) < maxSourcesEnergie*2 {
			r.Sources[s.Cle] = x
		}
	}
	b, err := json.Marshal(r)
	if err == nil {
		err = c.ecrireReglageAudite(q.r.Context(), cleReglageEnergie, string(b), "energie_reglee", strconv.FormatFloat(r.Prix, 'f', -1, 64)+" "+r.Devise+"/kWh", q)
	}
	c.retour(q, cheminEnergie, err, "réglages enregistrés")
}
