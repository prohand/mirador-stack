// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"math"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Page « Connexion Internet » (SPEC § 493) : paquets perdus et lenteurs de
// chaque site, heure par heure, d'après les sondes ping vers l'extérieur.
// Aucun essai en plus : la page relit ce que les sondes ont déjà mesuré.
//
// Avec deux cibles ou plus depuis un site, une heure n'est mauvaise que si
// elle l'est pour toutes : une cible en panne n'accuse pas la connexion.

const (
	cheminConnexion   = "/internet"
	maxCiblesInternet = 40
	perteMoyenne      = 0.005 // au-dessus : connexion moyenne
	perteMauvaise     = 0.02
	perteHeure        = 0.01 // une heure à montrer
	maxPiresHeures    = 10
)

type cibleInternet struct {
	Nom, Cible string
	Perte      float64
	Temps      time.Duration
	Heures     int
}

type heureInternet struct {
	Le     time.Time
	Perte  float64
	Temps  time.Duration // 0 : trop d'essais ratés pour le dire
	Muette bool          // aucun essai réussi de toute l'heure
}

type lienInternet struct {
	Instance, Site string
	Cibles         []cibleInternet
	Etat           string // ok, attention, erreur
	Perte          float64
	Habituel       time.Duration // temps de réponse du milieu
	Lent           time.Duration // dépassé 5 % du temps
	Coupe          time.Duration // sans aucune réponse
	HeuresPerte    int           // heures avec 1 % de perte ou plus
	Heures         int
	CourbePerte    template.HTML
	CourbeTemps    template.HTML
	PerteMax       float64
	TempsMax       time.Duration
	Semaine        []ligneChaleur
	Pires          []heureInternet
	Creneau        string // « mardi, 20 h – 21 h »
	CreneauPerte   float64

	lg i18n.Langue
}

type vueConnexion struct {
	Liens     []lienInternet
	Jours     int
	Colonnes  []string
	Autres    int // sondes ping vers le réseau local : pas montrées
	Incomplet bool
}

// dehors : cible d'un ping sur Internet, et non chez soi.
func dehors(cible string) bool {
	h := strings.Trim(strings.TrimSpace(cible), "[]")
	if a, err := netip.ParseAddr(h); err == nil {
		a = a.Unmap()
		return a.IsGlobalUnicast() && !a.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(a)
	}
	if x, _, err := net.SplitHostPort(h); err == nil {
		h = x
	}
	return domaines.Principal(h) != ""
}

// mesureHeure : une cible, une heure.
type mesureHeure struct{ succes, perte, temps float64 }

// perdu : part des paquets perdus. Un essai sans aucune réponse n'écrit pas
// de perte : il compte pour 100 %.
func (m mesureHeure) perdu() float64 {
	p := m.perte
	if math.IsNaN(p) {
		p = 0
	}
	return min(max(1-m.succes+m.succes*p, 0), 1)
}

func (c *Console) pageInternet(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	v := vueConnexion{Jours: 7}
	if q.r.URL.Query().Get("periode") == "30" {
		v.Jours = 30
	}
	for h := 0; h < 24; h += 3 {
		v.Colonnes = append(v.Colonnes, fmt.Sprintf("%02d h", h))
	}
	fin := q.t.Truncate(time.Hour)
	v.Liens, v.Autres = c.liensInternet(ctx, q.l, fin.Add(-time.Duration(v.Jours*24-1)*time.Hour), fin)
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "internet", "Connexion Internet", "sondes", v)
}

// liensInternet : la connexion de chaque site, de la première à la dernière
// heure (données par leur fin). autres : sondes ping du réseau local.
func (c *Console) liensInternet(ctx context.Context, l i18n.Langue, debut, fin time.Time) (liens []lienInternet, autres int) {
	ss, err := flotte.LireSondes(ctx, c.db)
	c.lectureRatee(ctx, "connexion Internet : sondes", err)
	sites := map[string]string{}
	ms, err := c.machines(ctx)
	c.lectureRatee(ctx, "connexion Internet : machines", err)
	for _, m := range ms {
		sites[m.Nom] = m.Site
	}
	par := map[string][]essais.Sonde{}
	n := 0
	for _, s := range ss {
		switch {
		case s.Type != essais.Ping || s.Pause:
		case !dehors(s.Cible):
			autres++
		case n < maxCiblesInternet:
			n++
			par[instanceDe(s)] = append(par[instanceDe(s)], s)
		}
	}
	if n > 0 && c.lecteur != nil {
		mesures := c.heuresInternet(ctx, debut, fin)
		for inst, x := range par {
			liens = append(liens, lienDe(l, inst, sites[inst], x, mesures, debut, fin))
		}
	}
	rang := map[string]int{"erreur": 0, "attention": 1, "ok": 2, "": 3}
	slices.SortFunc(liens, func(a, b lienInternet) int {
		return cmp.Or(cmp.Compare(rang[a.Etat], rang[b.Etat]), comparerNaturel(a.Instance, b.Instance))
	})
	return liens, autres
}

// heuresInternet : cleSonde → heure (s, sa fin) → mesures. Trois courbes, un
// point par heure.
func (c *Console) heuresInternet(ctx context.Context, debut, fin time.Time) map[string]map[int64]mesureHeure {
	out := map[string]map[int64]mesureHeure{}
	for _, x := range []struct {
		expr string
		dans func(*mesureHeure) *float64
	}{
		{`avg by (instance, sonde, cible) (avg_over_time(mirador_sonde_succes{type="ping"}[1h]))`, func(m *mesureHeure) *float64 { return &m.succes }},
		{`avg by (instance, sonde, cible) (avg_over_time(mirador_sonde_perte_ratio{type="ping"}[1h]))`, func(m *mesureHeure) *float64 { return &m.perte }},
		{`avg by (instance, sonde, cible) (quantile_over_time(0.5, mirador_sonde_duree_secondes{type="ping"}[1h]))`, func(m *mesureHeure) *float64 { return &m.temps }},
	} {
		cs, _, err := c.lecteur.Plage(ctx, x.expr, debut, fin, time.Hour)
		if err != nil {
			c.lectureRatee(ctx, "connexion Internet", err)
			return map[string]map[int64]mesureHeure{}
		}
		for _, cb := range cs {
			// Cible comprise : une sonde changée d'adresse ne mélange pas les deux.
			cle := cleSonde(cb.Etiquettes.Get("instance"), cb.Etiquettes.Get("sonde")) + "\x00" + cb.Etiquettes.Get("cible")
			if out[cle] == nil {
				out[cle] = map[int64]mesureHeure{}
			}
			for i, v := range cb.V {
				m, ok := out[cle][cb.T[i]/1000]
				if !ok {
					m = mesureHeure{math.NaN(), math.NaN(), math.NaN()}
				}
				*x.dans(&m) = v
				out[cle][cb.T[i]/1000] = m
			}
		}
	}
	return out
}

func lienDe(lg i18n.Langue, inst, site string, ss []essais.Sonde, mesures map[string]map[int64]mesureHeure, debut, fin time.Time) lienInternet {
	l := lienInternet{Instance: inst, Site: site, lg: lg}
	enTemps := func(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
	var series []map[int64]mesureHeure
	for _, s := range ss {
		m := mesures[cleSonde(inst, s.Nom)+"\x00"+s.Cible]
		series = append(series, m)
		x := cibleInternet{Nom: s.Nom, Cible: s.Cible}
		var temps []float64
		for _, h := range m {
			if math.IsNaN(h.succes) {
				continue
			}
			x.Heures++
			x.Perte += h.perdu()
			if h.succes > 0.5 && !math.IsNaN(h.temps) { // sinon : surtout des délais dépassés
				temps = append(temps, h.temps)
			}
		}
		if x.Heures > 0 {
			x.Perte /= float64(x.Heures)
		}
		if slices.Sort(temps); len(temps) > 0 {
			x.Temps = enTemps(temps[len(temps)/2])
		}
		l.Cibles = append(l.Cibles, x)
	}
	slices.SortFunc(l.Cibles, func(a, b cibleInternet) int { return comparerNaturel(a.Nom, b.Nom) })

	// La connexion : à chaque heure, la meilleure des cibles.
	type cumul struct {
		somme float64
		n     int
	}
	var semaine [7][24]cumul
	var ts []int64
	var pertes, reponses, tries []float64
	loc := fuseau.Load()
	for h := debut; !h.After(fin); h = h.Add(time.Hour) {
		perte, coupe, temps := math.NaN(), math.NaN(), math.NaN()
		for _, m := range series {
			x, ok := m[h.Unix()]
			if !ok || math.IsNaN(x.succes) {
				continue
			}
			if p := x.perdu(); math.IsNaN(perte) || p < perte {
				perte = p
			}
			if r := 1 - x.succes; math.IsNaN(coupe) || r < coupe {
				coupe = r
			}
			if x.succes > 0.5 && !math.IsNaN(x.temps) && (math.IsNaN(temps) || x.temps < temps) {
				temps = x.temps
			}
		}
		if math.IsNaN(perte) {
			continue
		}
		l.Heures++
		l.Perte += perte
		l.Coupe += time.Duration(coupe * float64(time.Hour))
		l.PerteMax = max(l.PerteMax, perte)
		ts, pertes, reponses = append(ts, h.UnixMilli()), append(pertes, 100*perte), append(reponses, 1000*temps)
		x := heureInternet{Le: h.Add(-time.Hour), Perte: perte, Muette: coupe >= 1}
		if !math.IsNaN(temps) {
			tries = append(tries, temps)
			x.Temps = enTemps(temps)
		}
		if perte >= perteHeure {
			l.HeuresPerte++
			l.Pires = append(l.Pires, x)
		}
		local := x.Le.In(loc)
		k := &semaine[(int(local.Weekday())+6)%7][local.Hour()]
		k.somme, k.n = k.somme+perte, k.n+1
	}
	if l.Heures == 0 {
		return l
	}
	l.Perte /= float64(l.Heures)
	if slices.Sort(tries); len(tries) > 0 {
		l.Habituel, l.Lent, l.TempsMax = enTemps(tries[len(tries)/2]), enTemps(tries[len(tries)*95/100]), enTemps(tries[len(tries)-1])
	}
	switch {
	case l.Perte >= perteMauvaise:
		l.Etat = "erreur"
	case l.Perte >= perteMoyenne:
		l.Etat = "attention"
	default:
		l.Etat = "ok"
	}
	if l.Heures >= 3 {
		l.CourbePerte = svgCourbeEchelleL(lg, ts, pertes, debut, fin, 0, false, "", 600, 90, true)
		l.CourbeTemps = svgCourbeEchelleL(lg, ts, reponses, debut, fin, 0, false, "", 600, 90, true)
	}
	slices.SortStableFunc(l.Pires, func(a, b heureInternet) int { return cmp.Compare(b.Perte, a.Perte) })
	l.Pires = l.Pires[:min(len(l.Pires), maxPiresHeures)]
	for j := range semaine {
		nom := i18n.T(lg, joursResume[j+1])
		x := ligneChaleur{Nom: nom}
		pire := -1.0
		for h, k := range semaine[j] {
			creneau := fmt.Sprintf("%s, %d h – %d h", nom, h, h+1)
			if k.n == 0 {
				x.Cellules = append(x.Cellules, celluleChaleur{"ch-vide", creneau + " · " + i18n.T(lg, "pas de données")})
				continue
			}
			p := k.somme / float64(k.n)
			pire = max(pire, p)
			x.Cellules = append(x.Cellules, celluleChaleur{classePerte(p), creneau + " · " + i18n.Tf(lg, "%s perdus", pourcentPerte(lg, p))})
			if p >= perteHeure && p > l.CreneauPerte {
				l.Creneau, l.CreneauPerte = creneau, p
			}
		}
		if pire >= 0 {
			x.Maximum = pourcentPerte(lg, pire)
		}
		l.Semaine = append(l.Semaine, x)
	}
	return l
}

// classePerte : teintes de la carte des heures.
func classePerte(p float64) string {
	for i, seuil := range []float64{0.10, 0.05, 0.02, 0.01, 0.002} {
		if p >= seuil {
			return "ch-" + string(rune('5'-i))
		}
	}
	return "ch-0"
}

// pourcentPerte : « 0,3 % », « 12 % ».
func pourcentPerte(l i18n.Langue, p float64) string {
	f := "%.1f %%"
	if p == 0 || p >= 0.0995 {
		f = "%.0f %%"
	}
	return i18n.Valeur(l, virgule(fmt.Sprintf(f, 100*p)))
}

// Pct et Ms : pour la page, dans sa langue.
func (l lienInternet) Pct(p float64) string { return pourcentPerte(l.lg, p) }
func (l lienInternet) Ms(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f ms", max(float64(d)/float64(time.Millisecond), 1))
}

// CoupeTexte : temps sans aucune réponse.
func (l lienInternet) CoupeTexte() string { return dureeArretL(l.lg, int64(l.Coupe.Seconds())) }
