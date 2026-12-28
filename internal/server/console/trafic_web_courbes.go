// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Courbes interactives du trafic web (SPEC § 442) : dessinées par
// graphes.js, comme celles des tableaux et des sondes. Valeurs sous le
// curseur, zoom, codes que l'on cache, plein écran, exports.

// courbeTW : une courbe de la page. JSON : ses données, posées dans la page
// (aucune demande de plus à l'ouverture) ; Adresse : où les redemander.
type courbeTW struct {
	Adresse, JSON string
	Rythme        int  // secondes entre deux demandes (0 : chaque minute)
	Fin           bool // zoom : relu avec plus de points
}

// couleursTW : une couleur fixe par famille de codes, la même que dans le
// tableau des sites.
var couleursTW = map[string]string{"2xx": "--ok", "3xx": "--info", "4xx": "--attention", "5xx": "--erreur"}

func periodeDeTW(cle string) periodeTW {
	if cle == "" {
		cle = periodeTWDefaut
	}
	for _, x := range periodesTW {
		if x.Cle == cle {
			return x
		}
	}
	return periodesTW[1]
}

// jsonRequetesTW : requêtes par minute, familles de codes empilées. Un
// instant sans aucun relevé reste vide : tracé à zéro, il ferait croire que
// le trafic s'est arrêté.
func jsonRequetesTW(q *req, grille []int64, cs []alertes.Courbe) jsonCourbe {
	piles, vus := empilerTW(cs, grille), instantsTW(cs)
	j := jsonCourbe{Unite: "req/min", Empile: true, X: secondesTW(grille)}
	for _, p := range piles {
		s := jsonSerie{Nom: p.Classe, Couleur: couleursTW[p.Classe], V: make([]*float64, len(p.V))}
		if s.Couleur == "" {
			s.Nom, s.Couleur = q.T("autre (TCP…)"), "--pale"
		}
		for i := range p.V {
			if !vus[grille[i]] {
				continue
			}
			v := math.Round(p.V[i]*100) / 100
			s.V[i] = &v
		}
		j.Series = append(j.Series, s)
	}
	return j
}

// jsonLatenceTW : médiane et p95 du temps de réponse, en secondes. Aucune
// série si les journaux n'ont pas la durée. AuDela : points à écrire
// « > 2,5 s » ; Calme : instants sans durée mesurée, en zone grise (un trou
// reste un trou quand rien n'a été relevé) ; Nb : requêtes mesurées par
// minute, dites au survol : un p95 sur trois requêtes ne vaut pas grand-chose
// (SPEC § 456). parCode : toutes les requêtes, pour ne pas écrire « aucune
// requête » quand il y en a, mais sans durée (SPEC § 460).
func jsonLatenceTW(q *req, grille []int64, ps []pointLatenceTW, parCode []alertes.Courbe) jsonCourbe {
	j := jsonCourbe{Unite: "s", X: secondesTW(grille), Fourchette: true, Nb: make([]float64, len(grille)), Total: make([]float64, len(grille))}
	for _, p := range empilerTW(parCode, grille) {
		for k, n := range p.V {
			j.Total[k] += n
		}
	}
	for k := range j.Total {
		j.Total[k] = math.Round(j.Total[k]*10) / 10
	}
	series := [2]jsonSerie{{Nom: q.T("médiane"), Couleur: "--accent"}, {Nom: "p95", Couleur: "--attention"}}
	for i := range series {
		s := &series[i]
		s.V = make([]*float64, len(grille))
		n := 0
		for _, p := range ps {
			k, ok := slices.BinarySearch(grille, p.t)
			if !ok || math.IsNaN(p.v[i]) {
				continue
			}
			v := math.Round(p.v[i]*1e5) / 1e5
			s.V[k] = &v
			if p.plus[i] {
				s.AuDela = append(s.AuDela, k)
			}
			n++
		}
		if n > 0 {
			j.Series = append(j.Series, *s)
		}
	}
	for _, p := range ps {
		k, ok := slices.BinarySearch(grille, p.t)
		if !ok {
			continue
		}
		j.Nb[k] = math.Round(p.nb*10) / 10
		if p.calme && len(j.Series) > 0 {
			j.Calme = append(j.Calme, k)
			if j.Total[k] > 0 {
				j.SansDuree = append(j.SansDuree, k)
			}
		}
	}
	return j
}

func secondesTW(grille []int64) []int64 {
	out := make([]int64, len(grille))
	for i, t := range grille {
		out[i] = t / 1000
	}
	return out
}

// courbesTW : les deux courbes de la page ; nil s'il n'y a rien à tracer.
func courbesTW(q *req, p periodeTW, v url.Values, grille []int64, parCode []alertes.Courbe, latence []pointLatenceTW) (requetes, temps *courbeTW) {
	faire := func(nom string, j jsonCourbe) *courbeTW {
		if len(grille) < 2 || len(j.Series) == 0 {
			return nil
		}
		b, err := json.Marshal(j)
		if err != nil {
			return nil
		}
		w := url.Values{"courbe": {nom}, "periode": {p.Cle}}
		for _, k := range []string{"machine", "serveur", "site"} {
			if x := filtreTW(v, k); x != "" {
				w.Set(k, x)
			}
		}
		out := &courbeTW{Adresse: "/data/web-traffic?" + w.Encode(), JSON: string(b), Fin: p.Pas > time.Minute}
		if out.Fin { // rien de neuf avant le prochain point
			out.Rythme = int(p.Pas / time.Second)
		}
		return out
	}
	return faire("requetes", jsonRequetesTW(q, grille, parCode)), faire("temps", jsonLatenceTW(q, grille, latence, parCode))
}

// partSansDuree : à partir de 5 % de requêtes sans durée, on le dit.
const partSansDuree = 0.05

// sansDureesTW : « Durée connue pour 14 % des requêtes. Journal sans durée
// sur : mail » ; vide si presque toutes ont leur durée, ou si aucune n'en a
// (la courbe le dit déjà). « autre » n'est pas compté : ce sont surtout des
// WebSocket (code 101), qui n'ont jamais de durée. Site par site : le même
// journal peut avoir deux formats (mailcow, SPEC § 461). Un site dont plus
// de la moitié des requêtes a une durée est bon : le reste, ce sont des
// attentes voulues (agents mirador, SPEC § 463), pas un journal à corriger.
func sansDureesTW(q *req, lignes []siteTW) string {
	var toutes, avec float64
	var machines []string // la plus chargée en premier, comme les lignes
	for _, l := range lignes {
		n := l.total - l.parClasse["autre"]
		if l.TCP || n <= 0 {
			continue // pas des requêtes HTTP
		}
		m := min(l.mesurees, n)
		if m > n/2 {
			m = n
		}
		toutes += n
		avec += m
		if n-m > partSansDuree*n && !slices.Contains(machines, l.Machine) {
			machines = append(machines, l.Machine)
		}
	}
	if avec <= 0 || toutes-avec <= partSansDuree*toutes {
		return ""
	}
	return q.Tf("Durée connue pour %s %% des requêtes.", q.V(pourcentTW(avec/toutes))) +
		" " + q.Tf("Journal sans durée sur : %s.", resumeNomsL(q.l, machines))
}

const pointsZoomTW = 120

// zoomTW : début, fin et pas d'un zoom (« de » et « a », secondes Unix),
// ramenés dans la période affichée. ok à false : pas de zoom demandé.
func zoomTW(v url.Values, p periodeTW, debut, fin time.Time) (d, f time.Time, pas time.Duration, ok bool) {
	de, err1 := strconv.ParseInt(v.Get("de"), 10, 64)
	a, err2 := strconv.ParseInt(v.Get("a"), 10, 64)
	if err1 != nil || err2 != nil || a <= de {
		return debut, fin, p.Pas, false
	}
	de, a = max(de, debut.Unix()), min(a, fin.Unix())
	if a <= de {
		return debut, fin, p.Pas, false
	}
	pas = p.Pas
	for _, x := range []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour, 3 * time.Hour} {
		if x < pas && time.Duration(a-de)*time.Second <= pointsZoomTW*x {
			pas = x
			break
		}
	}
	// Un point de chaque côté, sans sortir de la période.
	d, f = time.Unix(de, 0).Truncate(pas), time.Unix(a, 0).Truncate(pas).Add(pas)
	if f.After(fin) {
		f = fin
	}
	if f.Sub(d) < 2*pas {
		d = f.Add(-2 * pas)
	}
	return d, f, pas, true
}

// couvreTW : au moins neuf instants sur dix ont une valeur. Relevés anciens
// (un point toutes les 5 min, trop peu pour un zoom fin) ou agent arrêté :
// des trous passeraient pour « aucune requête ».
func couvreTW(cs []alertes.Courbe, grille []int64) bool {
	return len(instantsTW(cs))*10 >= len(grille)*9
}

// instantsTW : les instants qui ont au moins un relevé.
func instantsTW(cs []alertes.Courbe) map[int64]bool {
	vus := map[int64]bool{}
	for _, cb := range cs {
		for _, t := range cb.T {
			vus[t] = true
		}
	}
	return vus
}

// donneesCourbeTW : GET /data/web-traffic, une courbe en JSON. Avec « de »
// et « a » : seulement cette partie, avec plus de points.
func (c *Console) donneesCourbeTW(q *req) {
	v := q.r.URL.Query()
	if !c.traficWebActif() {
		q.w.WriteHeader(http.StatusNotFound)
		ecrireCourbe(q, jsonCourbe{Erreur: "trafic web désactivé"})
		return
	}
	ctx, p := q.r.Context(), periodeDeTW(v.Get("periode"))
	sel := selecteurTW(filtreTW(v, "machine"), filtreTW(v, "serveur"), filtreTW(v, "site"))
	fin := q.t.Truncate(p.Pas)
	debut := fin.Add(-p.Duree)
	temps := v.Get("courbe") == "temps"
	var cs, parCode []alertes.Courbe
	d, f, pas, zoom := zoomTW(v, p, debut, fin)
	if zoom {
		if c.lecteur == nil {
			ecrireCourbe(q, jsonCourbe{Erreur: "métriques indisponibles"})
			return
		}
		expr := exprTWCourbe
		if temps {
			expr = exprTWSeauxCourbe
		}
		fenetre := strconv.Itoa(int(max(pas, 2*time.Minute)/time.Second)) + "s"
		var err error
		cs, _, err = c.lecteur.Plage(ctx, fmt.Sprintf(expr, sel, fenetre), d, f, pas)
		if temps && err == nil { // toutes les requêtes, à côté de celles mesurées
			parCode, _, err = c.lecteur.Plage(ctx, fmt.Sprintf(exprTWCourbe, sel, fenetre), d, f, pas)
		}
		if err != nil {
			ecrireCourbe(q, jsonCourbe{Erreur: err.Error()})
			return
		}
	} else {
		m := c.mesuresTW(ctx, p, sel, debut, fin, true) // mêmes lectures que la page, même cache
		if m.err != nil {
			ecrireCourbe(q, jsonCourbe{Erreur: m.err.Error()})
			return
		}
		cs, parCode = m.req, m.req
		if temps {
			cs = m.seauxCourbe
		}
	}
	grille := grilleTW(d, f, pas)
	if zoom && !couvreTW(cs, grille) {
		cs, grille = nil, nil // la page garde les points qu'elle a déjà
	}
	if temps {
		ecrireCourbe(q, jsonLatenceTW(q, grille, latenceTW(cs), parCode))
		return
	}
	ecrireCourbe(q, jsonRequetesTW(q, grille, cs))
}
