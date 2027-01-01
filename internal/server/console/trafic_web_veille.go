// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Trafic web comparé à la veille, et ce qui mérite un coup d'œil (SPEC
// § 440). Les courbes montraient tout, mais ne disaient pas quoi regarder :
// un site qui ne reçoit plus rien disparaissait même du tableau.

const (
	minCompareTW = 50.0  // requêtes : en dessous, un écart ne veut rien dire
	minEcartTW   = 200.0 // pour signaler une hausse ou une chute
	foisTW       = 3.0
)

// decalageTW : à quoi comparer. Courtes périodes : la même heure hier
// (l'heure d'avant n'a pas le même public).
func decalageTW(p periodeTW) (time.Duration, string) {
	switch {
	case p.Duree < 24*time.Hour:
		return 24 * time.Hour, "hier à la même heure"
	case p.Duree == 24*time.Hour:
		return p.Duree, "les 24 h d'avant"
	case p.Duree <= 7*unJour:
		return p.Duree, "les 7 jours d'avant"
	}
	return 0, "" // 30 jours : ceux d'avant ne sont plus gardés (SPEC § 603)
}

// avantTW : requêtes de la période de comparaison (une lecture). Au-delà
// d'une heure, une série absente au début n'est pas comparable : l'agent ne
// lisait pas encore ce journal.
func (c *Console) avantTW(ctx context.Context, m *mesuresLuesTW, p periodeTW, sel string, debut, fin time.Time) []alertes.Echantillon {
	d, _ := decalageTW(p)
	if d == 0 {
		return nil
	}
	debut, fin = debut.Add(-d), fin.Add(-d)
	if p.Duree < 24*time.Hour {
		es, err := c.lecteur.Instant(ctx, fmt.Sprintf(exprTWSites, sel, p.Total), fin)
		m.incomplet = m.incomplet || lecturePassagere(ctx, err)
		return es
	}
	fenetre := strconv.FormatInt(int64(p.Pas/time.Second), 10) + "s"
	cs, _, err := c.lecteur.Plage(ctx, fmt.Sprintf(exprTWReqParPas, sel, fenetre), debut, fin, p.Pas)
	m.incomplet = m.incomplet || lecturePassagere(ctx, err)
	var out []alertes.Echantillon
	for _, cb := range cs {
		if len(cb.T) == 0 || cb.T[0] > debut.Add(3*p.Pas).UnixMilli() {
			continue
		}
		out = append(out, alertes.Echantillon{Etiquettes: cb.Etiquettes, Valeur: sommeApresTW(cb, debut.UnixMilli())})
	}
	return out
}

// sommeApresTW : somme des pas après d0 (le premier point couvre le pas
// d'avant la période).
func sommeApresTW(cb alertes.Courbe, d0 int64) (v float64) {
	for i, t := range cb.T {
		if t > d0 && i < len(cb.V) && !math.IsNaN(cb.V[i]) {
			v += cb.V[i]
		}
	}
	return v
}

// ecartTW : « + 35 % », « × 4 », « stable » ; "" si pas comparable.
func ecartTW(q *req, avant, maintenant float64) string {
	if avant < minCompareTW {
		return ""
	}
	r := maintenant / avant
	switch {
	case r >= foisTW:
		s := strconv.FormatFloat(r, 'f', 1, 64)
		if r >= 10 {
			s = strconv.FormatFloat(r, 'f', 0, 64)
		}
		return "× " + q.V(strings.TrimSuffix(s, ".0"))
	case math.Abs(r-1) < 0.05:
		return q.T("stable")
	case r > 1:
		return fmt.Sprintf("+ %.0f %%", (r-1)*100)
	}
	return fmt.Sprintf("− %.0f %%", (1-r)*100)
}

// regarderTW : un site à regarder.
type regarderTW struct {
	Classe              string // erreur, attention, info
	Titre               string
	Site, Lien, Detail  string
	Machine             string
	LienVoir, Voir      string
	Genre, Nom, Serveur string // pour la masquer ; Nom : site, comme dans les mesures
	Jusqu               int64  // masquée jusque-là ; 0 : sans fin
}

// comparerTW : écarts des sites et des cartes, et liste « À regarder ».
// lieux : lieu de chaque machine. Avant la 0.44.2, il prenait la place du nom
// du site (SPEC § 461) : ce faux site ne se compare à rien (SPEC § 463).
func (d *donneesTW) comparerTW(q *req, p periodeTW, v url.Values, lignes []siteTW, avant []alertes.Echantillon, lieux map[string]string) {
	faux := func(s *siteTW) bool { return s.Site != "" && s.Site == lieux[s.Machine] }
	_, quand := decalageTW(p)
	if quand != "" {
		quand = q.T(quand)
	}
	d.Quand = quand
	hier := map[string]siteTW{}
	for _, s := range rangerSitesTW(avant, nil, nil) {
		hier[s.Machine+"\x00"+s.Site+"\x00"+s.Serveur] = s
	}
	presente := map[string]bool{} // machines dont un journal est encore lu
	for _, m := range d.Sources {
		for _, s := range m.Sources {
			presente[m.Nom] = presente[m.Nom] || s.Etat == "lu"
		}
	}
	nom := func(s string) string {
		if s == "-" {
			return q.T("sans nom")
		}
		return s
	}
	ajouter := func(genre, classe, titre string, s *siteTW, detail, lien, voir string) {
		x := regarderTW{Genre: genre, Nom: s.Site, Serveur: s.Serveur,
			Classe: classe, Titre: q.T(titre), Site: nom(s.Site), Machine: s.Machine,
			Lien: lienTW(v, "site", s.Site), Detail: detail, LienVoir: lien, Voir: voir}
		if m := masqueDeTW(d.masques, x, q.t); m != nil {
			x.Jusqu = m.fin()
			d.Masquees = append(d.Masquees, x)
		} else if len(d.ARegarder) < maxRegarderTW {
			d.ARegarder = append(d.ARegarder, x)
		}
	}
	requetes := func(s *siteTW, plus ...string) string {
		x := url.Values{"site": {s.Site}, "machine": {s.Machine}}
		for i := 0; i+1 < len(plus); i += 2 {
			x.Set(plus[i], plus[i+1])
		}
		return "/web-traffic/requests?" + x.Encode()
	}
	var tot, totAvant float64
	var muets, erreurs, ecarts, lents []func()
	for i := range lignes {
		l := &lignes[i]
		k := l.Machine + "\x00" + l.Site + "\x00" + l.Serveur
		h, connu := hier[k]
		delete(hier, k)
		connu = connu && !faux(l)
		if connu {
			tot, totAvant = tot+l.total, totAvant+h.total
			l.Ecart = ecartTW(q, h.total, l.total)
		}
		if l.Site == "autres" {
			continue
		}
		if e := l.parClasse["5xx"]; !l.TCP && e >= 10 && e/l.total > 0.05 {
			lien, voir := "", ""
			if !d.SansDetail {
				lien, voir = requetes(l, "codes", "5xx"), q.T("les voir en direct")
				if d.Erreurs24h {
					lien, voir = requetes(l, "vue", "24h"), q.T("voir ces erreurs")
				}
			}
			texte := q.Tf("%s %% des réponses sont des 5xx", q.V(pourcentTW(e/l.total)))
			if cause := l.causeErreurs(q, e); cause != "" {
				texte += strings.Replace(q.T(" : "), " ", "\u00a0", 1) + cause // jamais « : » en début de ligne
			}
			erreurs = append(erreurs, func() {
				ajouter("erreurs", "erreur", "Erreurs du serveur", l, texte, lien, voir)
			})
		}
		switch {
		case !connu:
		case l.total >= foisTW*h.total && l.total-h.total >= minEcartTW && h.total >= minCompareTW:
			ecarts = append(ecarts, func() {
				ajouter("ecart", "info", "Beaucoup plus de requêtes", l, q.Tf("%s requêtes, contre %s %s", q.nombreTW(l.total), q.nombreTW(h.total), quand), "", "")
			})
		case l.total*foisTW <= h.total && h.total-l.total >= minEcartTW:
			ecarts = append(ecarts, func() {
				ajouter("ecart", "attention", "Beaucoup moins de requêtes", l, q.Tf("%s requêtes, contre %s %s", q.nombreTW(l.total), q.nombreTW(h.total), quand), "", "")
			})
		}
		if !math.IsNaN(l.p95) && l.p95 > lentTW && l.total >= minCompareTW {
			lien, voir := "", ""
			if !d.SansDetail {
				lien, voir = requetes(l, "lent", strconv.Itoa(int(lentTW*1000))), q.T("les voir en direct")
			}
			a, b := plusTW(l.p95, l.p95Plus)
			texte := q.Tf("une sur vingt dépasse %s %s", q.V(a), b)
			if cause := l.causeLenteur(q); cause != "" {
				texte += ", " + cause
			}
			lents = append(lents, func() {
				ajouter("lent", "attention", "Réponses lentes", l, texte, lien, voir)
			})
		}
	}
	// Restent les sites sans aucune requête cette fois (rangés, pour un
	// ordre stable).
	for _, s := range rangerSitesTW(avant, nil, nil) {
		k := s.Machine + "\x00" + s.Site + "\x00" + s.Serveur
		if h, reste := hier[k]; reste && !faux(&h) && h.total >= minCompareTW && s.Site != "autres" && presente[s.Machine] {
			totAvant += h.total
			muets = append(muets, func() {
				ajouter("muet", "erreur", "Ne reçoit plus rien", &h, q.Tf("%s requêtes %s", q.nombreTW(h.total), quand), "", "")
			})
		}
	}
	for _, l := range [][]func(){muets, erreurs, ecarts, lents} {
		for _, f := range l {
			f()
		}
	}
	if e := ecartTW(q, totAvant, tot); e != "" {
		d.Ecart = e + " · " + quand + q.T(" : ") + q.nombreTW(totAvant)
	}
}

const maxRegarderTW = 12

// quandTW : heure d'un point, avec le jour si la période en couvre plusieurs.
func quandTW(ms int64, duree time.Duration) string {
	f := "15:04"
	if duree >= 24*time.Hour {
		f = "02/01 15:04"
	}
	return time.UnixMilli(ms).In(fuseau.Load()).Format(f)
}
