// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"
	"net/url"
	"strconv"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
)

// Qui est lent, qui est en panne : le proxy ou l'application (SPEC § 599) ;
// et les liens des chiffres du haut vers leurs requêtes (SPEC § 600).

// Une lecture par famille : deux séries de temps et trois de 5xx par site, et
// seulement pour les journaux qui le disent.
const (
	exprTWApp = `sum by (instance, site, serveur, part) (increase(mirador_web_app_secondes_total%[1]s[%[2]s]))`
	exprTW5xx = `sum by (instance, site, serveur, origine) (increase(mirador_web_5xx_total%[1]s[%[2]s]))`
)

// origineTW : pour un site, ou pour tous.
type origineTW struct {
	app, mesure float64                       // secondes : dans l'application, et en tout
	e5xx        [protocole.NbOrigines]float64 // 5xx par origine
}

// poserOriginesTW : range ces mesures avec leur site.
func poserOriginesTW(lignes []siteTW, app, e5xx []alertes.Echantillon) {
	if len(app)+len(e5xx) == 0 {
		return
	}
	par := make(map[[3]string]*siteTW, len(lignes))
	for i := range lignes {
		l := &lignes[i]
		par[[3]string{l.Machine, l.Site, l.Serveur}] = l
	}
	de := func(e alertes.Echantillon) *siteTW {
		if math.IsNaN(e.Valeur) || math.IsInf(e.Valeur, 0) {
			return nil
		}
		return par[[3]string{e.Etiquettes.Get("instance"), e.Etiquettes.Get("site"), e.Etiquettes.Get("serveur")}]
	}
	for _, e := range app {
		if s := de(e); s != nil {
			if e.Etiquettes.Get("part") == "application" {
				s.app += e.Valeur
			} else {
				s.mesure += e.Valeur
			}
		}
	}
	for _, e := range e5xx {
		if s := de(e); s != nil {
			for o, nom := range protocole.NomsOrigines {
				if nom != "" && nom == e.Etiquettes.Get("origine") {
					s.e5xx[o] += e.Valeur
				}
			}
		}
	}
}

func originesTW(lignes []siteTW) (t origineTW) {
	for _, l := range lignes {
		t.app, t.mesure = t.app+l.app, t.mesure+l.mesure
		for o, n := range l.e5xx {
			t.e5xx[o] += n
		}
	}
	return t
}

// partApp : part du temps passée dans l'application (0 à 1) ; -1 : inconnue.
func (o origineTW) partApp() float64 {
	if o.mesure <= 0 {
		return -1
	}
	return min(1, max(0, o.app/o.mesure))
}

// partTexte : sans décimale, c'est un ordre de grandeur.
func partTexte(p float64) string { return strconv.Itoa(int(math.Round(p * 100))) }

// causeErreurs : d'où viennent surtout les 5xx ; "" : pas assez connu pour le
// dire (moins de la moitié d'une même origine, ou presque aucune erreur).
// total : toutes les 5xx, même celles dont le journal ne dit pas l'origine.
func (o origineTW) causeErreurs(q *req, total float64) string {
	tout := 0.0
	for _, n := range o.e5xx {
		tout += n
	}
	tout = max(tout, total)
	if tout < 1 {
		return ""
	}
	nombres := func(n float64) (string, string) { return q.nombreTW(math.Round(n)), q.nombreTW(math.Round(tout)) }
	switch {
	case o.e5xx[protocole.OrigineMuette] > tout/2:
		a, b := nombres(o.e5xx[protocole.OrigineMuette])
		return q.Tf("l'application n'a pas répondu (%s sur %s)", a, b)
	case o.e5xx[protocole.OrigineApp] > tout/2:
		a, b := nombres(o.e5xx[protocole.OrigineApp])
		return q.Tf("rendues par l'application (%s sur %s)", a, b)
	case o.e5xx[protocole.OrigineProxy] > tout/2:
		a, b := nombres(o.e5xx[protocole.OrigineProxy])
		return q.Tf("rendues par le proxy seul (%s sur %s)", a, b)
	}
	return ""
}

// causeLenteur : suite de « une sur vingt dépasse 1,4 s ».
func (o origineTW) causeLenteur(q *req) string {
	p := o.partApp()
	if p < 0 {
		return ""
	}
	t := partTexte(p)
	switch {
	case p >= 0.7:
		return q.Tf("à cause de l'application (%s %% du temps)", t)
	case p <= 0.3:
		return q.Tf("pas à cause de l'application (%s %% du temps)", t)
	}
	return q.Tf("application : %s %% du temps", t)
}

// liensKpi : page Requêtes HTTP, pour chaque chiffre du haut. Vides si les
// requêtes ne sont pas envoyées une à une (réglage).
type liensKpi struct{ Toutes, Erreurs, Lentes string }

func (d *donneesTW) liensKpiTW() (l liensKpi) {
	if d.SansDetail || d.Site == "autres" {
		return l
	}
	lien := func(cle, val string) string {
		v := url.Values{}
		for _, x := range [][2]string{{"machine", d.Machine}, {"site", d.Site}, {cle, val}} {
			if x[0] != "" && x[1] != "" {
				v.Set(x[0], x[1])
			}
		}
		if len(v) == 0 {
			return "/web-traffic/requests"
		}
		return "/web-traffic/requests?" + v.Encode()
	}
	l = liensKpi{Toutes: lien("", ""), Erreurs: lien("codes", "5xx"), Lentes: lien("lent", strconv.Itoa(int(lentTW*1000)))}
	if d.Erreurs24h { // les erreurs gardées, plutôt que d'attendre la prochaine
		l.Erreurs = lien("vue", "24h")
	}
	return l
}
