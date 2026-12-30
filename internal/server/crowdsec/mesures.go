// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/gardien"
)

// Mesures de CrowdSec (SPEC § 505), lues sur sa page /metrics : ce que montre
// « cscli metrics ». Compteurs depuis son démarrage ; la dernière heure vient
// des relevés gardés en mémoire. Rien n'est écrit sur le disque.

const (
	rythmeMesures  = 5 * time.Minute
	ecartReleves   = 15 * time.Minute // entre deux relevés gardés : 6 au plus
	couvreMesures  = time.Hour
	maxLignesMes   = 100 // par tableau
	tailleMesures  = 8 << 20
	MaxMesures     = 20 // adresses, tous CrowdSec réunis
	silenceMesures = 2 * time.Hour
)

// Tableau : ce que compte une ligne, et le sens de ses nombres.
type Tableau string

const (
	TabSource   Tableau = "source"   // lues, comprises, pas comprises, versées aux scénarios, écartées
	TabScenario Tableau = "scenario" // alertes, événements reçus, en cours, sans suite
	TabAnalyse  Tableau = "analyse"  // lignes vues, comprises, pas comprises
	TabBouncer  Tableau = "bouncer"  // demandes, réponses avec, réponses sans décision
	TabMachine  Tableau = "machine"  // demandes, dernier signe de vie
	TabWAF      Tableau = "waf"      // requêtes, bloquées
	TabRegle    Tableau = "regle"    // déclenchements
	TabDecision Tableau = "decision" // en cours
)

type valeursMes [5]float64

type cleMes struct {
	t   Tableau
	nom string
}

type releve struct {
	le time.Time
	v  map[cleMes]valeursMes
}

// sonde : une page /metrics suivie.
type sonde struct {
	client  *http.Client
	prive   bool
	releves []releve // du plus ancien au plus récent
}

// LigneMesure : une ligne d'un tableau.
type LigneMesure struct {
	Nom    string
	Total  [5]float64 // depuis le démarrage de CrowdSec
	Recent [5]float64 // depuis Mesures.Depuis
}

// Mesures d'une page /metrics.
type Mesures struct {
	Adresse, Nom string
	Le           time.Time // dernière lecture réussie
	Erreur       string
	Depuis       time.Duration // ce que couvre « Recent » ; 0 : un seul relevé
	Listes       time.Time     // dernières listes communautaires reçues
	Tableaux     map[Tableau][]LigneMesure
}

// AdresseMesures vérifie l'adresse d'une page /metrics.
func AdresseMesures(s string, prive bool) (string, error) {
	s, err := Adresse(s, prive)
	if err != nil {
		return "", errors.New("mesures : adresse attendue, comme http://10.0.0.5:6060/metrics sur un réseau privé")
	}
	if u, err := url.Parse(s); err == nil && u.Path == "" {
		s += "/metrics"
	}
	return s, nil
}

// Mesures : dernières connues, par numéro de CrowdSec.
func (s *Suivi) Mesures() map[int64][]Mesures {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := map[int64][]Mesures{}
	for _, x := range s.sources {
		if len(x.mesures) > 0 {
			m[x.id] = x.mesures
		}
	}
	return m
}

func (s *Suivi) lireMesures(ctx context.Context, x *source, t time.Time) {
	r := s.etatDe(x).Reglage
	for a, y := range x.sondes { // adresse retirée, ou réglage changé
		if !slices.Contains(r.Mesures, a) || y.prive != r.Prive {
			if s.HTTP == nil {
				y.client.CloseIdleConnections()
			}
			delete(x.sondes, a)
		}
	}
	out := make([]Mesures, len(r.Mesures))
	var attente sync.WaitGroup
	place := make(chan struct{}, 4)
	for i, a := range r.Mesures {
		y := x.sondes[a]
		if y == nil {
			y = &sonde{client: s.HTTP, prive: r.Prive}
			if y.client == nil {
				y.client = clientHTTP(cible{Adresse: a, Prive: r.Prive})
			}
			x.sondes[a] = y
		}
		attente.Go(func() {
			place <- struct{}{}
			defer func() { <-place }()
			defer gardien.Rattraper("CrowdSec")
			out[i] = y.lire(ctx, a, t)
		})
	}
	attente.Wait()
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	x.mesures = out
	s.mu.Unlock()
}

func (y *sonde) lire(ctx context.Context, adresse string, t time.Time) Mesures {
	m := Mesures{Adresse: adresse, Nom: adresse}
	if u, err := url.Parse(adresse); err == nil {
		m.Nom = u.Host
	}
	v, listes, err := y.demander(ctx, adresse)
	if err != nil {
		m.Erreur = err.Error()
	} else {
		y.garder(releve{t, v})
		m.Listes = listes
	}
	for len(y.releves) > 1 && t.Sub(y.releves[0].le) > silenceMesures {
		y.releves = slices.Delete(y.releves, 0, 1)
	}
	if len(y.releves) == 0 {
		return m
	}
	a, b := y.releves[0], y.releves[len(y.releves)-1]
	m.Le, m.Depuis, m.Tableaux = b.le, b.le.Sub(a.le), map[Tableau][]LigneMesure{}
	for cle, n := range b.v {
		l := LigneMesure{Nom: cle.nom, Total: n}
		// CrowdSec redémarré : ses compteurs sont repartis de zéro.
		for i, vieux := range a.v[cle] {
			if l.Recent[i] = n[i] - vieux; l.Recent[i] < 0 {
				l.Recent[i] = n[i]
			}
		}
		m.Tableaux[cle.t] = append(m.Tableaux[cle.t], l)
	}
	for _, l := range m.Tableaux {
		slices.SortFunc(l, func(a, b LigneMesure) int {
			return cmp.Or(cmp.Compare(b.Recent[0], a.Recent[0]), cmp.Compare(b.Total[0], a.Total[0]), strings.Compare(a.Nom, b.Nom))
		})
	}
	return m
}

// garder : le dernier relevé, et de quoi compter sur une heure. Un relevé tous
// les quarts d'heure suffit, et prend trois fois moins de mémoire.
func (y *sonde) garder(r releve) {
	if n := len(y.releves); n > 1 && y.releves[n-1].le.Sub(y.releves[n-2].le) < ecartReleves {
		y.releves = slices.Delete(y.releves, n-1, n)
	}
	for len(y.releves) > 1 && r.le.Sub(y.releves[1].le) >= couvreMesures {
		y.releves = slices.Delete(y.releves, 0, 1)
	}
	y.releves = append(y.releves, r)
}

func (y *sonde) demander(ctx context.Context, adresse string) (map[cleMes]valeursMes, time.Time, error) {
	ctx, fin := context.WithTimeout(ctx, 15*time.Second)
	defer fin()
	c := client{cible: cible{Adresse: adresse}, http: y.client}
	rep, err := c.envoyer(ctx, http.MethodGet, "", "", nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer rep.Body.Close()
	switch {
	case rep.StatusCode == http.StatusNotFound:
		return nil, time.Time{}, errors.New("rien à cette adresse : la page de CrowdSec finit par /metrics")
	case rep.StatusCode != http.StatusOK:
		return nil, time.Time{}, errReponse(rep)
	}
	return analyserMesures(rep.Body)
}

// place d'une mesure de CrowdSec dans les tableaux. noms : étiquettes qui
// font le nom de la ligne.
type placeMes struct {
	t    Tableau
	col  int
	noms []string
}

var placesMes = map[string]placeMes{
	"cs_parser_hits_total":                 {TabSource, 0, []string{"type", "source"}},
	"cs_parser_hits_ok_total":              {TabSource, 1, []string{"type", "source"}},
	"cs_parser_hits_ko_total":              {TabSource, 2, []string{"type", "source"}},
	"cs_bucket_poured_total":               {TabSource, 3, []string{"type", "source"}}, // aussi dans TabScenario
	"cs_node_wl_hits_ok_total":             {TabSource, 4, []string{"type", "source"}},
	"cs_bucket_overflowed_total":           {TabScenario, 0, []string{"name"}},
	"cs_buckets":                           {TabScenario, 2, []string{"name"}},
	"cs_bucket_underflowed_total":          {TabScenario, 3, []string{"name"}},
	"cs_node_hits_total":                   {TabAnalyse, 0, []string{"name"}},
	"cs_node_hits_ok_total":                {TabAnalyse, 1, []string{"name"}},
	"cs_node_hits_ko_total":                {TabAnalyse, 2, []string{"name"}},
	"cs_lapi_bouncer_requests_total":       {TabBouncer, 0, []string{"bouncer"}},
	"cs_lapi_decisions_ok_total":           {TabBouncer, 1, []string{"bouncer"}},
	"cs_lapi_decisions_ko_total":           {TabBouncer, 2, []string{"bouncer"}},
	"cs_lapi_machine_requests_total":       {TabMachine, 0, []string{"machine"}},
	"cs_machines_last_heartbeat_timestamp": {TabMachine, 1, []string{"machine"}},
	"cs_appsec_reqs_total":                 {TabWAF, 0, []string{"appsec_engine", "source"}},
	"cs_appsec_block_total":                {TabWAF, 1, []string{"appsec_engine", "source"}},
	"cs_appsec_rule_hits":                  {TabRegle, 0, []string{"rule_name"}},
	"cs_active_decisions":                  {TabDecision, 0, []string{"origin", "action"}},
}

var errMesures = errors.New("réponse illisible : est-ce bien la page /metrics de CrowdSec ?")

// analyserMesures : format texte de Prometheus, seulement les séries « cs_ » du
// tableau ci-dessus.
func analyserMesures(r io.Reader) (v map[cleMes]valeursMes, listes time.Time, err error) {
	v = map[cleMes]valeursMes{}
	par := map[Tableau]int{}
	ajouter := func(t Tableau, col int, nom string, n float64) {
		cle := cleMes{t, nom}
		x, deja := v[cle]
		if !deja {
			if par[t]++; par[t] > maxLignesMes {
				return
			}
		}
		if cle.t == TabMachine && col == 1 { // une date
			x[col] = max(x[col], n)
		} else {
			x[col] += n
		}
		v[cle] = x
	}
	borne := &io.LimitedReader{R: r, N: tailleMesures}
	sc := bufio.NewScanner(borne)
	sc.Buffer(nil, 64<<10)
	vues := 0
	for sc.Scan() {
		l := sc.Text()
		if !strings.HasPrefix(l, "cs_") {
			continue
		}
		vues++
		nom, reste, etiquettes := strings.Cut(l, "{")
		if !etiquettes {
			nom, reste, _ = strings.Cut(l, " ")
		}
		p, connu := placesMes[nom]
		if !connu && nom != "cs_capi_last_pull_timestamp" {
			continue
		}
		var etq map[string]string
		if etiquettes {
			if etq, reste, err = lireEtiquettes(reste); err != nil {
				return nil, listes, err
			}
		}
		c := strings.Fields(reste)
		if len(c) == 0 {
			return nil, listes, errMesures
		}
		n, err := strconv.ParseFloat(c[0], 64)
		if err != nil {
			return nil, listes, errMesures
		}
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			continue
		}
		if !connu {
			if n > 0 {
				listes = time.Unix(int64(n), 0)
			}
			continue
		}
		var morceaux []string
		for _, e := range p.noms {
			if x := nettoyer(etq[e], maxTexte); x != "" {
				morceaux = append(morceaux, x)
			}
		}
		if len(morceaux) == 0 {
			continue
		}
		ajouter(p.t, p.col, strings.Join(morceaux, " · "), n)
		if nom == "cs_bucket_poured_total" {
			if x := nettoyer(etq["name"], maxTexte); x != "" {
				ajouter(TabScenario, 1, x, n)
			}
		}
	}
	if sc.Err() != nil || borne.N <= 0 || vues == 0 {
		return nil, listes, errMesures
	}
	return v, listes, nil
}

// lireEtiquettes : « a="x",b="y"} reste », accolade ouvrante déjà lue.
func lireEtiquettes(s string) (map[string]string, string, error) {
	m := map[string]string{}
	for {
		s = strings.TrimLeft(s, " ,")
		if r, ok := strings.CutPrefix(s, "}"); ok {
			return m, r, nil
		}
		nom, r, ok := strings.Cut(s, `="`)
		if !ok {
			return nil, "", errMesures
		}
		var b strings.Builder
		i := 0
		for ; i < len(r) && r[i] != '"'; i++ {
			if r[i] == '\\' && i+1 < len(r) {
				if i++; r[i] == 'n' {
					b.WriteByte(' ')
					continue
				}
			}
			b.WriteByte(r[i])
		}
		if i >= len(r) {
			return nil, "", errMesures
		}
		m[nom], s = b.String(), r[i+1:]
	}
}
