// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/taches"
)

// Onglet « Chronologie » de la page Sauvegardes (SPEC § 417) : une ligne de
// temps par sauvegarde, avec ce qui s'est passé et ce qui est prévu. Rien de
// nouveau n'est gardé : c'est l'historique des tâches (60 dernières
// exécutions, SPEC § 95), lu une fois à l'ouverture de la page.
//
// Le dessin est en pour cent de la largeur : les pastilles restent rondes sur
// tous les écrans, sans script ni style dans la page.

const (
	maxLignesChrono = 50  // sauvegardes dessinées (problèmes d'abord)
	maxDetailChrono = 300 // exécutions écrites sous le dessin
	maxPrevues      = 200 // par sauvegarde
)

// marqueChrono : une pastille ; X et Fin en % de la période.
type marqueChrono struct {
	X, Fin float64 // début et fin
	Classe string  // ok, er, at, encours, retard, prevue, oubli
	Nb     int     // exécutions réunies (0 ou 1 : une seule)
	Titre  string
}

// Milieu : place du nombre dans une pastille allongée.
func (m marqueChrono) Milieu() float64 { return (m.X + m.Fin) / 2 }

// Large : assez pour y écrire.
func (m marqueChrono) Large() bool { return m.Fin-m.X >= 5 }

type rangChrono struct {
	Nom, Machine, Etat string // Etat : classe du point, comme la liste
	Reussies, Nb       int
	Resume             string // pour un lecteur d'écran
	Traits, Points     []marqueChrono
}

// passageChrono : une exécution, en texte.
type passageChrono struct {
	Quand, Nom, Machine, Duree, Taille, Etat string
	Classe                                   string // pastille : ok, erreur, attention
	Erreur                                   string // lien « Voir l'erreur »
	fin                                      time.Time
}

type journeeChrono struct {
	Titre    string
	Passages []passageChrono
}

type choixChrono struct {
	Titre, Lien string
	Actif       bool
}

// caseChrono : une colonne (un jour, trois heures ou cinq jours).
type caseChrono struct {
	Haut, Bas string
	X, L      float64
	Classe    string // auj, we, avenir
}

type chronoSauv struct {
	Choix                     []choixChrono
	Cases                     []caseChrono
	Vue                       string // 24h, 7j, 30j
	Maintenant                float64
	Heure                     string
	Lignes                    []rangChrono
	Prevues                   []passageChrono // la prochaine de chaque sauvegarde, la plus proche d'abord
	Jours                     []journeeChrono
	Nb, NbEchec, NbInhabituel int
	Filtree                   bool // la page est filtrée : problèmes, site ou recherche
	Coupee, DetailCoupe       bool
}

// fenetreChrono : début, fin et colonnes. Des jours entiers (ou des tranches
// de 3 h), pour que deux nuits se comparent d'un coup d'œil ; autant après
// maintenant qu'avant, 10 jours pour la vue de 30 jours.
func fenetreChrono(lg i18n.Langue, vue string, t time.Time) (debut, fin time.Time, cases []caseChrono) {
	loc := fuseau.Load()
	t = t.In(loc)
	a, m, j := t.Date()
	n, pas := 14, func(i int) time.Time { return time.Date(a, m, j-6+i, 0, 0, 0, 0, loc) }
	switch vue {
	case "24h":
		h := t.Hour() - t.Hour()%3 - 24
		n, pas = 17, func(i int) time.Time { return time.Date(a, m, j, h+3*i, 0, 0, 0, loc) }
	case "30j":
		n, pas = 8, func(i int) time.Time { return time.Date(a, m, j-29+5*i, 0, 0, 0, 0, loc) }
	}
	debut, fin = pas(0), pas(n)
	for i := range n {
		de, a := pas(i), pas(i+1)
		c := caseChrono{X: 100 * float64(de.Sub(debut)) / float64(fin.Sub(debut)), L: 100 * float64(a.Sub(de)) / float64(fin.Sub(debut))}
		jour, num, _ := strings.Cut(joursL(lg, de.Format("Mon 02")), " ")
		c.Haut, c.Bas = jour, num
		switch vue {
		case "24h":
			if c.Haut = ""; de.Hour() < 3 || i == 0 {
				c.Haut = jour + " " + num
			}
			c.Bas = de.Format("15") + " h"
		case "30j":
			c.Bas = de.Format("02/01")
		default:
			if d := de.Weekday(); d == time.Saturday || d == time.Sunday {
				c.Classe = "we"
			}
		}
		if de.After(t) {
			c.Classe += " avenir"
		} else if a.After(t) {
			c.Classe += " auj"
		}
		c.Classe = strings.TrimSpace(c.Classe)
		cases = append(cases, c)
	}
	return debut, fin, cases
}

// chronologieSauv : le contenu de l'onglet, pour les sauvegardes déjà
// filtrées de la page.
func (c *Console) chronologieSauv(ctx context.Context, q *req, d *vueSauvegardes) chronoSauv {
	v := chronoSauv{Vue: q.r.URL.Query().Get("chrono"), Heure: q.t.In(fuseau.Load()).Format("15:04"), Filtree: d.Probleme || d.Site != "" || d.Q != ""}
	if v.Vue != "24h" && v.Vue != "30j" {
		v.Vue = "7j"
	}
	var debut, fin time.Time
	debut, fin, v.Cases = fenetreChrono(q.l, v.Vue, q.t)
	f := feuilleChrono{q: q, debut: debut, fin: fin, serre: 1.9}
	if v.Vue == "30j" {
		f.serre = 1.3 // pastilles plus petites
	}
	v.Maintenant = f.pos(q.t)
	for _, x := range []struct{ cle, titre string }{{"24h", "24 heures"}, {"7j", "7 jours"}, {"30j", "30 jours"}} {
		u, _ := url.Parse(lienSauvegardes(d.Probleme, d.Site, d.Q))
		p := u.Query()
		p.Set("chrono", x.cle)
		v.Choix = append(v.Choix, choixChrono{q.T(x.titre), "/backups?" + p.Encode() + "#chronologie", x.cle == v.Vue})
	}
	lignes := d.Lignes
	if len(lignes) > maxLignesChrono {
		lignes, v.Coupee = lignes[:maxLignesChrono], true
	}
	var cles []string
	for _, l := range lignes {
		if l.Tache != nil {
			cles = append(cles, l.Tache.T.Cle)
		}
	}
	hist, err := taches.Historiques(ctx, c.db, cles, taches.GardeesParTache)
	c.lectureRatee(ctx, "chronologie des sauvegardes", err)
	for _, l := range lignes {
		f.ligne(&v, l, hist)
	}
	byFin := func(a, b passageChrono) int { return a.fin.Compare(b.fin) }
	slices.SortStableFunc(v.Prevues, byFin)
	slices.SortStableFunc(f.tous, func(a, b passageChrono) int { return byFin(b, a) })
	v.Jours, v.DetailCoupe = joursChrono(q, f.tous)
	return v
}

// feuilleChrono : la feuille où l'on dessine.
type feuilleChrono struct {
	q          *req
	debut, fin time.Time
	serre      float64 // en dessous de cet écart, deux pastilles se touchent
	tous       []passageChrono
}

func (f *feuilleChrono) pos(t time.Time) float64 {
	return min(100, max(0, 100*float64(t.Sub(f.debut))/float64(f.fin.Sub(f.debut))))
}

// moment : « ven 25/12 02:14 ».
func (f *feuilleChrono) moment(t time.Time) string {
	return joursL(f.q.l, t.In(fuseau.Load()).Format("Mon 02/01 15:04"))
}

func (f *feuilleChrono) duree(d time.Duration) string { return i18n.Valeur(f.q.l, dureeLisible(d)) }

// ligne : une sauvegarde. Les textes du survol commencent par l'état ; le
// script de la page met chaque partie séparée par « · » sur sa ligne.
func (f *feuilleChrono) ligne(v *chronoSauv, l ligneSauv, hist map[string][]taches.Execution) {
	q := f.q
	x := rangChrono{Nom: l.Nom, Machine: l.Machine, Etat: l.EtatClasse}
	var passees, prevues, autres []marqueChrono
	marque := func(de, a time.Time, classe, titre string) marqueChrono {
		return marqueChrono{X: f.pos(de), Fin: f.pos(a), Classe: classe, Titre: titre}
	}
	var h []taches.Execution
	if l.Tache != nil {
		notees := hist[l.Tache.T.Cle]
		h = derniereDevant(notees, l.Tache.T.Releve)
		if n := len(notees); n >= taches.GardeesParTache && notees[n-1].Fin.After(f.debut) {
			x.Traits = append(x.Traits, marque(f.debut, debutDe(notees[n-1]), "oubli", q.T("Plus gardé")+" · "+q.T("seules les 60 dernières exécutions le sont")))
		}
	} else if !l.Fin.IsZero() { // fichier contrôlé : seule sa date est connue
		h = []taches.Execution{{Fin: l.Fin}}
	}
	var ko, drole int
	for i := len(h) - 1; i >= 0; i-- { // la plus ancienne d'abord
		e := h[i]
		if !e.Fin.After(f.debut) || e.Fin.After(q.t.Add(time.Minute)) {
			continue
		}
		x.Nb++
		p := passageChrono{Quand: e.Fin.In(fuseau.Load()).Format("15:04"), Nom: l.Nom, Machine: l.Machine, Classe: "ok", Etat: "OK", fin: e.Fin}
		classe, etat := "ok", q.T("Réussie")
		switch {
		case e.Code != 0:
			classe, p.Classe, p.Etat = "er", "erreur", i18n.Tf(q.l, "échec (code %d)", e.Code)
			if i == 0 && l.Tache != nil {
				p.Erreur = l.Tache.T.Cle
				if l.Tache.T.Source == "ping" {
					p.Erreur = "ping:" + strconv.FormatInt(l.Tache.T.ID, 10)
				}
			}
		case l.Tache == nil && l.Categorie == sauvEchec:
			classe, p.Classe, p.Etat = "er", "erreur", l.EtatTexte
		case i == 0 && l.Categorie == sauvAttention:
			classe, p.Classe, p.Etat = "at", "attention", l.EtatTexte
		case dureeAnormale(h[i:], e):
			classe, p.Classe, p.Etat = "at", "attention", q.T("Durée anormale")
		}
		switch classe {
		case "ok":
			x.Reussies++
		case "er":
			ko++
			etat = p.Etat
		case "at":
			drole++ // réussie quand même
			x.Reussies++
			etat = p.Etat
		}
		titre := majusculeDebut(etat) + " · " + f.moment(e.Fin)
		if t := e.Duree(); t > 0 {
			p.Duree = f.duree(t)
			titre += " · " + q.Tf("durée %s", p.Duree)
		}
		if e.Octets > 0 {
			p.Taille = i18n.Valeur(q.l, taches.TailleTexte(e.Octets))
			titre += " · " + p.Taille
		}
		m := marque(debutDe(e), e.Fin, classe, titre)
		if classe == "ok" {
			passees = f.reunir(passees, m, "%d réussies")
		} else {
			autres = append(autres, m)
		}
		f.tous = append(f.tous, p)
	}
	if t := l.Tache; t != nil {
		r := t.T.Releve
		if r.Debut.After(r.Fin) && !r.Debut.After(q.t) {
			autres = append(autres, marque(r.Debut, q.t, "encours", q.T("En cours")+" · "+q.Tf("depuis %s", f.duree(q.t.Sub(r.Debut)))))
		}
		if e := t.Etat.Echeance; !e.IsZero() && q.t.After(e) {
			x.Traits = append(x.Traits, marque(e, q.t, "retard", q.T("En retard")+" · "+q.Tf("attendue avant le %s", f.moment(e))))
		}
		for i, p := range prochaines(t, h, q.t, f.fin) {
			titre := q.T("Prévue") + " · " + f.moment(p)
			if i == 0 {
				v.Prevues = append(v.Prevues, passageChrono{Quand: f.moment(p), Nom: l.Nom, Machine: l.Machine, Etat: i18n.Valeur(q.l, "dans "+dureeLisible(p.Sub(q.t))), fin: p})
			}
			prevues = f.reunir(prevues, marque(p, p, "prevue", titre), "%d prévues")
		}
	}
	x.Points = append(append(prevues, passees...), autres...) // ce qui ne va pas par-dessus
	x.Resume = l.Nom + i18n.T(q.l, " : ") + i18n.Pluriel(q.l, float64(x.Nb), q.Tf("%d exécution(s)", x.Nb))
	if ko > 0 {
		x.Resume += ", " + q.Tf("%d en échec", ko)
	}
	v.Nb, v.NbEchec, v.NbInhabituel = v.Nb+x.Nb, v.NbEchec+ko, v.NbInhabituel+drole
	v.Lignes = append(v.Lignes, x)
}

// reunir : des pastilles qui se toucheraient n'en font qu'une, allongée, avec
// leur nombre.
func (f *feuilleChrono) reunir(l []marqueChrono, m marqueChrono, texte string) []marqueChrono {
	k := len(l) - 1
	if k < 0 || m.Fin-l[k].Fin >= f.serre {
		return append(l, m)
	}
	l[k].Nb = max(l[k].Nb, 1) + 1
	l[k].Fin = m.Fin
	_, reste, _ := strings.Cut(m.Titre, " · ")
	l[k].Titre = f.q.Tf(texte, l[k].Nb) + " · " + f.q.Tf("la dernière : %s", reste)
	return l
}

func debutDe(e taches.Execution) time.Time {
	if e.Debut.IsZero() || e.Debut.After(e.Fin) {
		return e.Fin
	}
	return e.Debut
}

// derniereDevant : l'historique, plus la dernière exécution relevée si elle
// n'est pas encore notée ; la plus récente d'abord.
func derniereDevant(hist []taches.Execution, r taches.Releve) []taches.Execution {
	if r.Fin.IsZero() || len(hist) > 0 && !r.Fin.Truncate(time.Second).After(hist[0].Fin) {
		return hist
	}
	e := taches.Execution{Debut: r.Debut, Fin: r.Fin, Code: r.Code}
	e.Octets, _ = r.Taille()
	return append([]taches.Execution{e}, hist...)
}

// prochaines : exécutions à venir jusqu'à fin. La première est celle annoncée
// par l'outil s'il le dit ; les suivantes suivent le rythme constaté, sinon la
// fréquence réglée. Rythme irrégulier et rien de réglé : pas d'invention.
func prochaines(l *ligneTache, h []taches.Execution, t, fin time.Time) (out []time.Time) {
	loc := fuseau.Load()
	rythme := rythmeConstate(h)
	if rythme == 0 {
		rythme = l.T.Periode
	}
	jours := int(math.Round(rythme.Hours() / 24))
	entiers := jours > 0 && (rythme-time.Duration(jours)*24*time.Hour).Abs() <= time.Hour
	repos := map[time.Weekday]bool{}
	if entiers && jours == 1 {
		repos = joursSans(h, loc)
	}
	suivante := func(p time.Time) time.Time {
		if !entiers {
			return p.Add(rythme)
		}
		p = p.In(loc) // même heure locale, aussi au changement d'heure
		for range 7 {
			p = time.Date(p.Year(), p.Month(), p.Day()+jours, p.Hour(), p.Minute(), 0, 0, loc)
			if !repos[p.Weekday()] {
				break
			}
		}
		return p
	}
	var p time.Time
	switch {
	case l.Prochaine.After(t) && !l.ProchaineEstimee:
		p = l.Prochaine
	case rythme < time.Minute || len(h) == 0:
		return nil
	default:
		p = debutDe(h[0])
		if saut := t.Sub(p); saut > 2*rythme && !entiers { // vieille : sans tourner en rond
			p = p.Add(saut / rythme * rythme)
		}
		for i := 0; !p.After(t); i++ {
			if i > 400 {
				return nil
			}
			p = suivante(p)
		}
	}
	for ; p.Before(fin) && len(out) < maxPrevues; p = suivante(p) {
		out = append(out, p)
		if rythme < time.Minute {
			break
		}
	}
	return out
}

// rythmeConstate : écart habituel entre deux débuts, s'il est régulier. Zéro :
// pas assez d'exécutions, ou irrégulier.
func rythmeConstate(h []taches.Execution) time.Duration {
	var l []time.Duration
	for i := 1; i < len(h) && len(l) < 20; i++ {
		l = append(l, debutDe(h[i-1]).Sub(debutDe(h[i])))
	}
	if len(l) < 3 {
		return 0
	}
	tries := slices.Sorted(slices.Values(l))
	m, pareils := tries[len(tries)/2], 0
	for _, x := range l {
		if (x - m).Abs() <= m/10 {
			pareils++
		}
	}
	if m <= 0 || pareils*10 < len(l)*6 {
		return 0
	}
	return m
}

// joursSans : jours de la semaine sans aucune exécution, vu sur deux semaines
// au moins (sauvegarde du lundi au vendredi).
func joursSans(h []taches.Execution, loc *time.Location) map[time.Weekday]bool {
	out := map[time.Weekday]bool{}
	if len(h) == 0 || debutDe(h[0]).Sub(debutDe(h[len(h)-1])) < 13*24*time.Hour {
		return out
	}
	for j := time.Sunday; j <= time.Saturday; j++ {
		out[j] = !slices.ContainsFunc(h, func(e taches.Execution) bool { return debutDe(e).In(loc).Weekday() == j })
	}
	return out
}

// joursChrono : les exécutions en texte, les plus récentes d'abord, par jour.
func joursChrono(q *req, l []passageChrono) (out []journeeChrono, coupe bool) {
	if len(l) > maxDetailChrono {
		l, coupe = l[:maxDetailChrono], true
	}
	loc := fuseau.Load()
	a, m, j := q.t.In(loc).Date()
	hier := time.Date(a, m, j-1, 12, 0, 0, 0, loc).Format(time.DateOnly)
	for _, p := range l {
		f := p.fin.In(loc)
		titre := joursL(q.l, f.Format("Mon 02/01"))
		switch f.Format(time.DateOnly) {
		case q.t.In(loc).Format(time.DateOnly):
			titre = q.T("Aujourd'hui")
		case hier:
			titre = q.T("Hier")
		}
		if len(out) == 0 || out[len(out)-1].Titre != titre {
			out = append(out, journeeChrono{Titre: titre})
		}
		out[len(out)-1].Passages = append(out[len(out)-1].Passages, p)
	}
	return out, coupe
}
