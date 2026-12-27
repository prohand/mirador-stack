// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Coupure de courant (SPEC § 436, demande du 26/12).
//
// Quand l'onduleur d'un site passe sur batterie, les machines du site qui se
// taisent sont presque toujours éteintes par la coupure. Au lieu d'un message
// pour l'onduleur puis un par machine : un message « Coupure de courant »,
// les machines regroupées dans sa suite, et un message au retour.
//
//   - l'onduleur : une alerte d'une règle de courant (réglage « règles de
//     courant »), sur une machine ou un équipement qui a un site ;
//   - les machines : alertes de panne (« règles de panne ») du même site,
//     commencées entre MargeAvantCourant avant la coupure et
//     MargeApresCourant après son retour ;
//   - un NAS qui s'éteint, batterie vide, ne donne plus l'état de l'onduleur :
//     son alerte se ferme dans mirador, mais le courant n'est pas revenu.
//     Avant d'annoncer la fin, l'état de l'onduleur est relu (Options.
//     Onduleur) ; absent, la coupure continue.
//
// Différence avec « site injoignable » (site.go) : une partie des machines
// suffit, et la cause est connue. Coût : un parcours des alertes suivies
// toutes les 5 s, et une requête toutes les 30 s par onduleur qui ne répond
// plus. Rien en base.

const (
	// MargeAvantCourant : l'onduleur est lu chaque minute et son alerte
	// attend 1 min ; une machine sans onduleur se tait donc un peu avant.
	MargeAvantCourant = 5 * time.Minute
	// MargeApresCourant : machine vue muette juste après une coupure courte.
	MargeApresCourant = 10 * time.Minute
	// AttenteSuiteCourant : entre deux messages qui n'annoncent que des
	// machines de plus (elles s'éteignent l'une après l'autre).
	AttenteSuiteCourant = 15 * time.Minute
	// onduleurRelu : entre deux lectures d'un onduleur qui ne répond plus.
	onduleurRelu = 30 * time.Second
	// onduleurPerduMax : au-delà, un onduleur qui ne répond plus est oublié.
	onduleurPerduMax = 24 * time.Hour
)

// prefixeCourant : clé des groupes d'une coupure de courant.
const prefixeCourant = "courant:"

// EtatOnduleur : ce que l'onduleur d'une machine dit en ce moment.
type EtatOnduleur int

const (
	OnduleurInconnu  EtatOnduleur = iota // mesure que mirador ne sait pas lire : l'alerte seule compte
	OnduleurSecteur                      // le courant est là
	OnduleurBatterie                     // sur batterie
	OnduleurAbsent                       // plus de réponse
)

// ReglesCourantDefaut : règles fournies qui veulent dire « sur batterie ».
func ReglesCourantDefaut() []string {
	return []string{"NasOnduleurSurBatterie", "SynologyOnduleurSurBatterie", "OnduleurReseauSurBatterie"}
}

// Courantes : règles de courant en vigueur (vide en base : celles fournies).
func (r *Reglages) Courantes() []string {
	if len(r.ReglesCourant) == 0 {
		return ReglesCourantDefaut()
	}
	return r.ReglesCourant
}

// PoserCourantes : garde la liste, rien si c'est celle fournie.
func (r *Reglages) PoserCourantes(l []string) {
	if slices.Equal(l, ReglesCourantDefaut()) {
		l = nil
	}
	r.ReglesCourant = l
}

// Courant : coupure de courant d'un message.
type Courant struct {
	Regles    []string  // règles de courant : leurs alertes sont l'onduleur, pas une machine muette
	Onduleurs []string  // machines dont l'onduleur est sur batterie
	Perdu     bool      // l'onduleur ne répond plus
	Revenu    bool      // le courant est revenu
	Depuis    time.Time // début de la coupure
	Fin       time.Time // retour du courant
}

// coupureCourant : coupure suivie d'un site.
type coupureCourant struct{ debut, fin time.Time } // fin zéro : en cours

// estOnduleur : l'alerte dit-elle « sur batterie » ?
func (s *Sourdine) estOnduleur(a *alertes.Alerte) bool { return s != nil && s.reglesCourant[a.Regle] }

// siteCourant : site de l'alerte ("" : pas de regroupement).
func (s *Sourdine) siteCourant(a *alertes.Alerte) string {
	if s == nil {
		return ""
	}
	return siteAlerte(a, s.siteMachine)
}

// finOnduleur (sous verrou) : l'alerte de l'onduleur s'est fermée ; elle
// reste suivie jusqu'à ce que son état soit relu.
func (s *suivi) finOnduleur(fin time.Time) { s.perdue, s.fin, s.reluLe = true, fin, time.Time{} }

// relireOnduleurs : onduleurs dont l'alerte s'est fermée. Courant revenu : la
// fin est annoncée ; sinon la coupure continue. Requêtes hors verrou.
func (g *Aiguilleur) relireOnduleurs(ctx context.Context, t time.Time) {
	type lecture struct {
		s    *suivi
		a    alertes.Alerte
		etat EtatOnduleur
	}
	var a []lecture
	g.mu.Lock()
	for _, gr := range g.groupes {
		for h, s := range gr.alertes {
			switch {
			case !s.perdue || s.resolue:
			case t.Sub(s.fin) > onduleurPerduMax:
				delete(gr.alertes, h)
				delete(g.deplacees, h)
				g.oublier(s.a.ID)
			case t.Sub(s.reluLe) >= onduleurRelu:
				s.reluLe = t
				a = append(a, lecture{s: s, a: s.a})
			}
		}
	}
	g.mu.Unlock()
	if len(a) == 0 {
		return
	}
	ctx, annuler := context.WithTimeout(ctx, 5*time.Second)
	defer annuler()
	for i := range a {
		if g.opt.Onduleur != nil {
			a[i].etat = g.opt.Onduleur(ctx, a[i].a.Machine(), a[i].a.ActiveLe)
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, x := range a {
		s := x.s
		if !s.perdue { // de nouveau sur batterie entre-temps
			continue
		}
		s.absent = x.etat == OnduleurAbsent
		if x.etat != OnduleurSecteur && x.etat != OnduleurInconnu {
			s.relu = true
			continue
		}
		s.a.Etat, s.a.Fin = alertes.Resolue, s.fin
		if s.relu { // revenu bien après la fermeture de l'alerte
			s.a.Fin = t
		}
		s.resolue, s.perdue = true, false
	}
}

// suivreCourant (sous verrou) : coupures en cours ou finies depuis peu, puis
// les alertes de ces sites passent dans le groupe de la coupure.
func (g *Aiguilleur) suivreCourant(t time.Time) {
	enCours := map[string]time.Time{} // site → premier passage sur batterie
	finies := map[string]time.Time{}
	for _, gr := range g.groupes {
		for _, s := range gr.alertes {
			if !g.sourdine.estOnduleur(&s.a) {
				continue
			}
			site := g.sourdine.siteCourant(&s.a)
			if site == "" {
				continue
			}
			if s.resolue {
				if s.a.Fin.After(finies[site]) {
					finies[site] = s.a.Fin
				}
				if _, ok := g.courants[site]; !ok { // coupure finie pendant un arrêt du serveur
					g.courants[site] = &coupureCourant{debut: debutActif(&s.a), fin: s.a.Fin}
				}
			} else if d, ok := enCours[site]; !ok || debutActif(&s.a).Before(d) {
				enCours[site] = debutActif(&s.a)
			}
		}
	}
	for site, d := range enCours {
		c := g.courants[site]
		if c == nil || !c.fin.IsZero() && d.After(c.fin) {
			g.courants[site] = &coupureCourant{debut: d}
			continue
		}
		c.fin = time.Time{}
		if d.Before(c.debut) {
			c.debut = d
		}
	}
	for site, c := range g.courants {
		if _, ok := enCours[site]; ok {
			continue
		}
		if c.fin.IsZero() {
			if c.fin = finies[site]; c.fin.IsZero() {
				c.fin = t
			}
		}
		if g.groupes[prefixeCourant+site] == nil && t.Sub(c.fin) > MargeApresCourant {
			delete(g.courants, site)
		}
	}
	if len(g.courants) == 0 {
		return
	}
	for cle, gr := range g.groupes {
		if strings.HasPrefix(cle, prefixeCourant) {
			continue
		}
		for h, s := range gr.alertes {
			site := g.sourdine.siteCourant(&s.a)
			c := g.courants[site]
			if c == nil || !g.sourdine.estOnduleur(&s.a) && (s.resolue || !g.sourdine.estPanne(&s.a) || !c.couvre(debutActif(&s.a))) {
				continue
			}
			g.deplacer(gr, h, s, prefixeCourant+site)
		}
		if len(gr.alertes) == 0 {
			delete(g.groupes, cle)
		}
	}
	g.fondreOnduleurs()
}

// couvre : une panne commencée à d peut-elle venir de cette coupure ?
func (c *coupureCourant) couvre(d time.Time) bool {
	return !d.Before(c.debut.Add(-MargeAvantCourant)) && (c.fin.IsZero() || !d.After(c.fin.Add(MargeApresCourant)))
}

// deplacer (sous verrou) : l'alerte passe dans un autre groupe et y reste
// jusqu'à sa fin.
func (g *Aiguilleur) deplacer(gr *groupe, h labels.Labels, s *suivi, cle string) {
	x := g.groupes[cle]
	if x == nil {
		x = &groupe{cle: cle, note: cle, cree: debutActif(&s.a), alertes: map[labels.Labels]*suivi{}}
		g.groupes[cle] = x
	}
	if d := debutActif(&s.a); d.Before(x.cree) {
		x.cree = d
	}
	x.alertes[h] = s
	delete(gr.alertes, h)
	g.deplacees[h] = cle
}

// fondreOnduleurs (sous verrou) : l'état est dans les étiquettes (« OB »
// puis « OB LB », batterie faible) : une alerte se ferme, une autre s'ouvre
// pour le même onduleur. La nouvelle prend la suite, sans message.
func (g *Aiguilleur) fondreOnduleurs() {
	for cle, gr := range g.groupes {
		if !strings.HasPrefix(cle, prefixeCourant) {
			continue
		}
		for h, s := range gr.alertes {
			if !s.perdue {
				continue
			}
			for _, n := range gr.alertes {
				if n != s && !n.perdue && !n.resolue && n.a.Regle == s.a.Regle && n.a.Machine() == s.a.Machine() {
					n.notifiee = n.notifiee || s.notifiee
					delete(gr.alertes, h)
					delete(g.deplacees, h)
					g.oublier(s.a.ID)
					break
				}
			}
		}
	}
}

// courantDe (sous verrou) : coupure du groupe, nil si ce n'en est pas une.
func (g *Aiguilleur) courantDe(gr *groupe) *Courant {
	site, ok := strings.CutPrefix(gr.cle, prefixeCourant)
	if !ok {
		return nil
	}
	c := &Courant{}
	for r := range g.sourdine.reglesCourant {
		c.Regles = append(c.Regles, r)
	}
	sort.Strings(c.Regles)
	if x := g.courants[site]; x != nil {
		c.Depuis, c.Fin, c.Revenu = x.debut, x.fin, !x.fin.IsZero()
	}
	for _, s := range gr.alertes {
		if s.resolue || !g.sourdine.estOnduleur(&s.a) {
			continue
		}
		c.Perdu = c.Perdu || s.absent && s.perdue
		if n := s.a.Machine(); n != "" && !slices.Contains(c.Onduleurs, n) {
			c.Onduleurs = append(c.Onduleurs, n)
		}
	}
	sort.Strings(c.Onduleurs)
	return c
}

// attenteSuite : intervalle avant un message qui n'annonce que des machines
// de plus. L'onduleur et les retours gardent l'intervalle réglé.
func (g *Aiguilleur) attenteSuite(c *Courant, nouvelles, resolues []alertes.Alerte, intervalle time.Duration) time.Duration {
	if c == nil || len(resolues) > 0 {
		return intervalle
	}
	for i := range nouvelles {
		if g.sourdine.estOnduleur(&nouvelles[i]) {
			return intervalle
		}
	}
	return max(intervalle, AttenteSuiteCourant)
}

// muettes : alertes des machines, sans celles de l'onduleur.
func (c *Courant) muettes(as []alertes.Alerte) []alertes.Alerte {
	var out []alertes.Alerte
	for _, a := range as {
		if !slices.Contains(c.Regles, a.Regle) {
			out = append(out, a)
		}
	}
	return out
}

// titreCourant : titre court (push, ntfy, e-mail).
func (m *Message) titreCourant(l i18n.Langue) string {
	n := len(nomsMachines(m.Courant.muettes(m.Actives)))
	switch {
	case len(m.Actives) == 0:
		return i18n.Tf(l, "Courant revenu : site %s", m.Site)
	case m.Courant.Revenu:
		return i18n.Tf(l, "Courant revenu : site %s (encore muettes : %d)", m.Site, n)
	case n > 0:
		return i18n.Tf(l, "Coupure de courant : site %s (machines muettes : %d)", m.Site, n)
	}
	return i18n.Tf(l, "Coupure de courant : site %s", m.Site)
}

// texteCourant : message d'une coupure de courant.
func texteCourant(b *strings.Builder, m *Message, o Mise, e, gras, code func(string) string) {
	l, c := o.Langue, m.Courant
	heure := func(t time.Time) string { return dateCourte(l, t.In(o.Fuseau)) }
	liste := func(titre string, noms []string) {
		if len(noms) == 0 {
			return
		}
		x := make([]string, len(noms))
		for i := range noms {
			x[i] = code(noms[i])
		}
		fmt.Fprintf(b, "%s %s\n", e(i18n.T(l, titre)), strings.Join(x, ", "))
	}
	icone, titre := pastille(m.Gravite), i18n.Tf(l, "Coupure de courant : site %s", m.Site)
	if c.Revenu || len(m.Actives) == 0 {
		titre = i18n.Tf(l, "Courant revenu : site %s", m.Site)
	}
	if len(m.Actives) == 0 {
		icone = "✅"
	}
	fmt.Fprintf(b, "%s %s\n", icone, gras(titre))
	switch {
	case c.Revenu && !c.Depuis.IsZero():
		b.WriteString(e(i18n.Tf(l, "Coupure de %s (%s → %s).", dureeL(l, c.Fin.Sub(c.Depuis)), heure(c.Depuis), heure(c.Fin))) + "\n")
	case !c.Depuis.IsZero():
		b.WriteString(e(i18n.Tf(l, "Depuis %s (%s).", heure(c.Depuis), dureeL(l, m.Le.Sub(c.Depuis)))) + "\n")
	}
	liste("Onduleur sur batterie :", c.Onduleurs)
	if c.Perdu {
		b.WriteString(e(i18n.T(l, "L'onduleur ne répond plus : batterie vide, ou appareil qui le surveille éteint.")) + "\n")
	}
	if c.Revenu {
		liste("Encore muettes, à rallumer peut-être :", nomsMachines(c.muettes(m.Actives)))
	} else {
		liste("Machines muettes :", nomsMachines(c.muettes(m.Actives)))
	}
	liste("Machines revenues :", nomsMachines(c.muettes(m.Resolues)))
	if len(m.Actives) > 0 && !c.Revenu {
		b.WriteString(e(i18n.T(l, "Les machines du site qui s'éteignent sont ajoutées à cette alerte ; un message au retour du courant.")) + "\n")
	}
	if o.Lien != "" {
		b.WriteString(e(o.Lien+"/outages?site="+url.QueryEscape(m.Site)) + "\n")
	}
}

// nomsMachines : machines des alertes, une fois chacune, triées.
func nomsMachines(as []alertes.Alerte) []string {
	var noms []string
	for i := range as {
		if n := as[i].Machine(); n != "" && !slices.Contains(noms, n) {
			noms = append(noms, n)
		}
	}
	sort.Strings(noms)
	return noms
}
