// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/messagerie"
)

// Onglet « Graphiques » de la messagerie (SPEC § 482) : tout est compté à
// l'ouverture sur les messages déjà gardés ; la file d'attente et le
// remplissage des boîtes viennent des séries relevées chaque minute.

const (
	boitesTracees   = 4  // les plus pleines
	domainesTraces  = 10 // correspondants
	rythmeGraphMail = 300
	insistantesMax  = 5
)

// periodeGraphMail : Barre : durée d'une barre ; Point : écart entre deux
// points des séries.
type periodeGraphMail struct {
	Cle, Nom, Par string
	Jours         int
	Barre, Point  time.Duration
}

var periodesGraphMail = []periodeGraphMail{
	{"24h", "24 heures", "par heure", 1, time.Hour, 10 * time.Minute},
	{"7j", "7 jours", "par 6 heures", 7, 6 * time.Hour, time.Hour},
	{"30j", "30 jours", "par jour", 30, 24 * time.Hour, 6 * time.Hour},
}

// bornes : la dernière barre est celle en cours. Barres calées sur l'heure de
// mirador ; après un changement d'heure, celles d'avant sont décalées d'une
// heure.
func (p periodeGraphMail) bornes(t time.Time) (debut, fin, pas int64) {
	t = t.In(fuseau.Load())
	jour := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	pas = int64(p.Barre / time.Second)
	fin = jour.Unix() + ((t.Unix()-jour.Unix())/pas+1)*pas
	return fin - int64(p.Jours)*86400, fin, pas
}

type courbeMail struct {
	*courbeTW
	Titre, Aide string
	Large       bool
	Serie       bool                  // relevée chaque minute, pas comptée par barre
	Insistantes []messagerie.EchecCnx // sous « Mots de passe refusés » (§ 483)
}

type echangeMail struct {
	messagerie.Echange
	Part int // de la plus longue barre, en %
}

type trancheMail struct {
	T int64
	messagerie.Volume
}

type graphiquesMail struct {
	P        periodeGraphMail
	Periodes []choixMail
	Courbes  []courbeMail
	Total    messagerie.Volume
	Tranches []trancheMail // les mêmes nombres, à lire ; les vides n'y sont pas
	Echanges []echangeMail
}

// PartEcartes : indésirables et refusés, en % de ce qui arrive.
func (g graphiquesMail) PartEcartes() float64 {
	mauvais := g.Total.Indesirables + g.Total.Refuses
	if mauvais == 0 {
		return 0
	}
	return 100 * float64(mauvais) / float64(mauvais+g.Total.Recus)
}

func (d *donneesMail) periodeGraph(cle string) periodeGraphMail {
	for _, p := range periodesGraphMail {
		if p.Cle == cle && (p.Jours <= 7 || d.R.Jours > 7) {
			return p
		}
	}
	return periodesGraphMail[1]
}

func (c *Console) graphiquesMail(q *req, d *donneesMail) error {
	ctx, g := q.r.Context(), &d.H
	g.P = d.periodeGraph(q.r.URL.Query().Get("periode"))
	lien := func(plus ...string) url.Values {
		w := url.Values{}
		if len(d.Serveurs) > 1 {
			w.Set("serveur", d.R.ID)
		}
		for i := 0; i < len(plus); i += 2 {
			w.Set(plus[i], plus[i+1])
		}
		return w
	}
	for _, p := range periodesGraphMail {
		if p.Jours > 7 && d.R.Jours <= 7 { // rien d'aussi vieux
			break
		}
		g.Periodes = append(g.Periodes, choixMail{etatMail: etatMail{Nom: p.Nom, Cle: p.Cle}, Pris: p.Cle == g.P.Cle, Lien: avecValeurs(cheminMail, lien("vue", "graphiques", "periode", p.Cle))})
	}
	debut, fin, pas := g.P.bornes(q.t)
	v, err := d.suivi.Volumes(ctx, debut, fin, pas)
	if err != nil {
		return err
	}
	for i, x := range v {
		g.Total.Recus += x.Recus
		g.Total.Envoyes += x.Envoyes
		g.Total.Internes += x.Internes
		g.Total.Indesirables += x.Indesirables
		g.Total.Refuses += x.Refuses
		if x != (messagerie.Volume{}) {
			g.Tranches = append(g.Tranches, trancheMail{debut + int64(i)*pas, x})
		}
	}
	slices.Reverse(g.Tranches)
	for _, x := range []courbeMail{
		{Titre: "Messages", Large: true, courbeTW: &courbeTW{Adresse: "messages"}},
		{Titre: "Indésirables et refusés", Aide: "Refusés après analyse par l'antispam. Ceux refusés avant : onglet Protection.", courbeTW: &courbeTW{Adresse: "filtres"}},
		{Titre: "Mots de passe refusés", courbeTW: &courbeTW{Adresse: "essais"}},
		{Titre: "Délai de livraison", Aide: "De l'arrivée sur votre serveur à l'acceptation par l'autre. Médiane : la moitié des messages part plus vite.", courbeTW: &courbeTW{Adresse: "delai"}},
		{Titre: "File d'attente", Aide: "Messages que l'autre serveur n'a pas encore acceptés.", courbeTW: &courbeTW{Adresse: "file"}},
		{Titre: "Boîtes les plus pleines", Aide: "mirador prévient à 95 %.", courbeTW: &courbeTW{Adresse: "boites"}},
	} {
		nom := x.Adresse
		j, err := c.courbeMail(ctx, q, d, nom, g.P, v)
		if err != nil {
			return err
		}
		if len(j.Series) == 0 && (nom == "boites" || nom == "filtres" && !d.Mailcow) {
			continue // ce serveur ne le dit pas
		}
		b, err := json.Marshal(j)
		if err != nil {
			return err
		}
		x.JSON, x.Rythme = string(b), rythmeGraphMail
		if x.Serie = j.Tranche == 0; x.Serie {
			x.Rythme = max(x.Rythme, int(g.P.Point/time.Second))
		}
		if nom == "essais" {
			if x.Insistantes, _, err = d.suivi.EchecsCnx(ctx, time.Unix(debut, 0), insistantesMax); err != nil {
				return err
			}
			ips := make([]string, len(x.Insistantes))
			for i, y := range x.Insistantes {
				ips[i] = y.IP
			}
			d.P.Hebergeurs, d.AVous = c.nomsReseaux(ips), c.aVousMail(q)
			if err := c.listeMail(q, d, ips); err != nil {
				return err
			}
		}
		x.Adresse = "/data/mail?" + lien("courbe", nom, "periode", g.P.Cle).Encode()
		g.Courbes = append(g.Courbes, x)
	}
	l, err := d.suivi.Echanges(ctx, time.Unix(debut, 0), domainesTraces)
	for _, x := range l {
		g.Echanges = append(g.Echanges, echangeMail{x, max(1, 100*x.Total()/l[0].Total())})
	}
	return err
}

// barresMail : une série par colonne ; un instant de plus, vide, pour que la
// dernière barre tienne dans le dessin.
func barresMail(debut, fin, pas int64, series ...jsonSerie) jsonCourbe {
	j := jsonCourbe{Unite: "nombre", Tranche: pas, Barres: true, Empile: len(series) > 1}
	for t := debut; t <= fin; t += pas {
		j.X = append(j.X, t)
	}
	rien := true
	for i := range series {
		for _, v := range series[i].V {
			rien = rien && (v == nil || *v == 0)
		}
		for len(series[i].V) < len(j.X) {
			series[i].V = append(series[i].V, nil)
		}
	}
	if !rien {
		j.Series = series
	}
	return j
}

func serieMail[T any](nom, couleur string, l []T, f func(T) float64) jsonSerie {
	s := jsonSerie{Nom: nom, Couleur: couleur, V: make([]*float64, len(l))}
	for i, x := range l {
		if v := f(x); !math.IsNaN(v) {
			s.V[i] = &v
		}
	}
	return s
}

// courbeMail : v : volumes déjà lus, sinon nil.
func (c *Console) courbeMail(ctx context.Context, q *req, d *donneesMail, nom string, p periodeGraphMail, v []messagerie.Volume) (j jsonCourbe, err error) {
	debut, fin, pas := p.bornes(q.t)
	if v == nil && (nom == "messages" || nom == "filtres") {
		if v, err = d.suivi.Volumes(ctx, debut, fin, pas); err != nil {
			return j, err
		}
	}
	type vol = messagerie.Volume
	switch nom {
	case "messages":
		j = barresMail(debut, fin, pas,
			serieMail(q.T("Reçus"), "--mail-recu", v, func(x vol) float64 { return float64(x.Recus) }),
			serieMail(q.T("Envoyés"), "--mail-envoye", v, func(x vol) float64 { return float64(x.Envoyes) }),
			serieMail(q.T("Internes"), "--mail-interne", v, func(x vol) float64 { return float64(x.Internes) }))
		j.Vide = q.T("Aucun message sur cette période.")
	case "filtres":
		j = barresMail(debut, fin, pas,
			serieMail(q.T("Indésirables"), "--attention-trait", v, func(x vol) float64 { return float64(x.Indesirables) }),
			serieMail(q.T("Refusés"), "--erreur", v, func(x vol) float64 { return float64(x.Refuses) }))
		j.Vide = q.T("Aucun message écarté.")
	case "essais":
		l, err := d.suivi.Essais(ctx, debut, fin, pas)
		if err != nil {
			return j, err
		}
		j = barresMail(debut, fin, pas, serieMail(q.T("Essais ratés"), "--erreur", l, func(n int) float64 { return float64(n) }))
		j.Vide = q.T("Aucun mot de passe refusé.")
	case "delai":
		l, err := d.suivi.Delais(ctx, debut, fin, pas)
		if err != nil {
			return j, err
		}
		faire := func(f func(messagerie.Delai) float64) func(messagerie.Delai) float64 {
			return func(x messagerie.Delai) float64 {
				if x.N == 0 {
					return math.NaN()
				}
				return f(x)
			}
		}
		j = barresMail(debut, fin, pas,
			serieMail(q.T("médiane"), "--accent", l, faire(func(x messagerie.Delai) float64 { return x.Milieu })),
			serieMail(q.T("95 % avant"), "--attention", l, faire(func(x messagerie.Delai) float64 { return x.Haut })))
		j.Unite, j.Barres, j.Empile, j.Fourchette = "s", false, false, true
		j.Vide = q.T("Aucun message livré à l'extérieur.")
	case "file", "boites":
		return c.seriesMail(ctx, q, d, nom, p)
	default:
		return j, fmt.Errorf("courbe inconnue")
	}
	return j, nil
}

// seriesMail : file d'attente et remplissage des boîtes, le plus haut entre
// deux points.
func (c *Console) seriesMail(ctx context.Context, q *req, d *donneesMail, nom string, p periodeGraphMail) (j jsonCourbe, err error) {
	if c.lecteur == nil {
		return j, nil
	}
	fin := q.t.Truncate(p.Point)
	debut := fin.AddDate(0, 0, -p.Jours)
	grille := grilleTW(debut, fin, p.Point)
	fenetre := "}[" + strconv.Itoa(int(p.Point/time.Second)) + "s]))"
	etq := "serveur=" + strconv.Quote(d.R.Nom)
	j = jsonCourbe{Unite: "nombre", X: secondesTW(grille), Vide: q.T("Pas encore de relevé.")}
	expr := "max(max_over_time(mirador_mail_file_differes{" + etq + fenetre
	var boites []string
	if nom == "boites" {
		j.Unite = "percentunit"
		for _, b := range d.E.Boites { // les plus pleines d'abord
			if b.Pourcent > 0 && len(boites) < boitesTracees {
				boites = append(boites, b.Adresse)
			}
		}
		if len(boites) == 0 {
			return jsonCourbe{}, nil
		}
		motifs := make([]string, len(boites))
		for i, b := range boites {
			motifs[i] = regexp.QuoteMeta(b)
		}
		expr = "max by (boite) (max_over_time(mirador_mail_boite_ratio{" + etq + ",boite=~" + strconv.Quote(strings.Join(motifs, "|")) + fenetre
	}
	cs, _, err := c.lecteur.Plage(ctx, expr, debut, fin, p.Point)
	if err != nil { // les autres graphiques restent
		c.journal.Warn("messagerie : graphiques", "erreur", err)
		return jsonCourbe{Unite: j.Unite, Erreur: "métriques indisponibles"}, nil
	}
	for _, cb := range cs {
		s := jsonSerie{Nom: q.T("Messages en attente"), Couleur: "--accent", V: pointsBase(grille, cb, 0)}
		if nom == "boites" {
			s.Nom, s.Couleur = cb.Etiquettes.Get("boite"), ""
		}
		if s.V != nil {
			j.Series = append(j.Series, s)
		}
	}
	slices.SortStableFunc(j.Series, func(a, b jsonSerie) int { return slices.Index(boites, a.Nom) - slices.Index(boites, b.Nom) })
	return j, nil
}

// donneesCourbeMail : GET /data/mail, un graphique en JSON.
func (c *Console) donneesCourbeMail(q *req) {
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	if !d.Pret {
		q.w.WriteHeader(http.StatusNotFound)
		ecrireCourbe(q, jsonCourbe{Erreur: "courbe inconnue"})
		return
	}
	v := q.r.URL.Query()
	j, err := c.courbeMail(q.r.Context(), q, &d, v.Get("courbe"), d.periodeGraph(v.Get("periode")), nil)
	if err != nil {
		j = jsonCourbe{Erreur: err.Error()}
	}
	ecrireCourbe(q, j)
}
