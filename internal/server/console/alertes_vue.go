// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
)

// Page Alertes (SPEC § 28, maquette validée le 15/11) : compteurs par
// gravité, alertes en cours groupées par machine ou par règle, actions sur
// la ligne (acquitter, silence, graphique), mini-courbe des 6 dernières
// heures avec le seuil, rechargement toutes les 30 s.

// vueAlerte : une alerte en cours prête à afficher.
type vueAlerte struct {
	resumeAlerte
	Courbe template.HTML // mini-courbe SVG (vide : pas de courbe)
	// « Vérifier maintenant » sur la ligne (SPEC § 184) : nil pour une
	// alerte sans machine à agent (équipement, sonde, collecteur).
	Verif *vueVerif
	// Prochain : prochain contrôle de la règle (compte à rebours).
	Prochain *prochainControle
}

// groupeAlertes : alertes d'une machine (ou d'une règle).
type groupeAlertes struct {
	Titre, Lien string
	Gravites    []string
	Alertes     []vueAlerte
	// Grand parc (SPEC § 141) : clé du groupe (actions de groupe) et
	// résumé (« 271 machines · Paris 88, Lyon 71, + 12 sites »).
	Cle    string
	Resume string
	Ouvert bool
}

// donneesEnCours : bloc « en cours » (page et fragment rechargé).
type donneesEnCours struct {
	Vue                              string // machine, regle, liste
	Critiques, Avertissements, Infos int
	Total                            int
	Groupes                          []groupeAlertes
	Liste                            []resumeAlerte
	Attente                          []resumeAlerte          // pas encore des alertes
	Prises                           []resumeAlerte          // prises en charge (SPEC § 30)
	Masquees                         []resumeAlerte          // conséquences d'une alerte plus grave (bloc replié)
	Sites                            []notif.SiteInjoignable // sites injoignables (SPEC § 39)
	Retour                           string                  // page après une action sur une ligne
	Grand                            bool                    // beaucoup d'alertes : groupes repliés, pas de mini-courbes
	// Gravite : tuile choisie (critical, warning, info), "" : toutes ;
	// FiltreGravite : bandeau « Filtré sur … · tout voir ».
	Gravite       string
	FiltreGravite filtreSur
}

// maxCourbes : mini-courbes calculées par affichage (coût borné).
const maxCourbes = 30

func vueAlertesValide(v string) string {
	if v == "regle" || v == "liste" || v == "site" {
		return v
	}
	return "machine"
}

// cleGroupeAlerte : groupe d'une alerte selon la vue (machine, règle, site).
func cleGroupeAlerte(r resumeAlerte, vue string, sites map[string]string) (cle, titre, lien string) {
	switch {
	case vue == "site":
		s := sites[r.Machine]
		if s == "" {
			return "s:", "sans site", "/machines"
		}
		return "s:" + s, "Site " + s, "/machines?site=" + url.QueryEscape(s)
	case vue == "regle" || r.Machine == "":
		return "r:" + r.Regle, libelleRegle(r.Regle), "/alerts?regle=" + url.QueryEscape(r.Regle)
	}
	if r.Machine == instanceServeur {
		// Alertes du serveur lui-même (sonde vue de l'extérieur…) : pas une
		// machine, sa page est « Santé de mirador » (revue du 11/12 : 404).
		return r.Machine, r.Machine, "/mirador-health"
	}
	return r.Machine, r.Machine, "/machines/" + url.PathEscape(r.Machine)
}

// sitesMachines : site de chaque machine (vue « par site », résumés).
func (c *Console) sitesMachines(ctx context.Context) map[string]string {
	out := map[string]string{}
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			out[m.Nom] = m.Site
		}
	}
	return out
}

// graviteTuile : gravité d'une tuile (critical, warning, info), "" sinon.
func graviteTuile(g string) string {
	switch g {
	case alertes.Critique, alertes.Avertissement, "info":
		return g
	}
	return ""
}

// enCoursVueG : alertes en cours groupées, avec leurs mini-courbes (titres
// des groupes et résumés dans la langue l), limitées à une gravité (tuiles Critiques,
// Avertissements, Infos : SPEC § 182, revue de l'interface du 10/12 ;
// elles menaient toutes à la même page). Les compteurs des tuiles restent
// ceux de toutes les alertes en cours.
func (c *Console) enCoursVueG(ctx context.Context, l i18n.Langue, vue, gravite string, t time.Time) donneesEnCours {
	d := donneesEnCours{Vue: vueAlertesValide(vue), Gravite: graviteTuile(gravite)}
	d.Retour = "/alerts?vue=" + url.QueryEscape(d.Vue)
	if d.Gravite != "" {
		d.Retour += "&gravite=" + d.Gravite
	}
	rs, attente := separerAttente(filtrerAlertes(ctx, c.alertesEnCours("")))
	rs, d.Prises = separerPrises(rs)
	rs, d.Masquees = separerMasquees(rs)
	d.Attente = attente
	if c.opt.Aiguilleur != nil {
		d.Sites = c.opt.Aiguilleur.SitesInjoignables()
		if p := perimetreDe(ctx); p != nil { // compte limité : ses sites seulement
			var garde []notif.SiteInjoignable
			for _, s := range d.Sites {
				for _, m := range s.Machines {
					if p.voit(m) {
						garde = append(garde, s)
						break
					}
				}
			}
			d.Sites = garde
		}
	}
	d.Total = len(rs)
	for _, r := range rs {
		switch r.Gravite {
		case alertes.Critique:
			d.Critiques++
		case alertes.Avertissement:
			d.Avertissements++
		default:
			d.Infos++
		}
	}
	if d.Gravite != "" {
		garde := make([]resumeAlerte, 0, len(rs))
		for _, r := range rs {
			g := r.Gravite
			if g != alertes.Critique && g != alertes.Avertissement {
				g = "info"
			}
			if g == d.Gravite {
				garde = append(garde, r)
			}
		}
		rs = garde
		texte := map[string]string{alertes.Critique: "les alertes critiques", alertes.Avertissement: "les avertissements", "info": "les infos"}[d.Gravite]
		d.FiltreGravite = filtreSur{i18n.T(l, texte), "/alerts?vue=" + url.QueryEscape(d.Vue)}
	}
	if d.Vue == "liste" {
		d.Liste = rs
		return d
	}
	exprs := map[string]string{}
	if regles, err := alertes.ListerRegles(ctx, c.db); err == nil {
		for _, r := range regles {
			exprs[r.Nom] = r.Expr
		}
	}
	etiquettes := map[int64]labels.Labels{}
	if c.opt.Alertes != nil {
		for _, a := range c.opt.Alertes.EnCours() {
			etiquettes[a.ID] = a.Etiquettes
		}
	}
	index := map[string]int{}
	n := 0
	sites := c.sitesMachines(ctx)
	parNom := map[string]flotte.InfoMachine{} // bouton « Vérifier » (SPEC § 184)
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			parNom[m.Nom] = m
		}
	}
	// Grand parc : au-delà de maxCourbes alertes, groupes repliés (le plus
	// grave ouvert) et pas de mini-courbes (30 requêtes toutes les 30 s
	// par onglet ouvert, pour des courbes que personne ne déplie).
	d.Grand = len(rs) > maxCourbes
	for _, r := range rs {
		cle, titre, lien := cleGroupeAlerte(r, d.Vue, sites)
		i, ok := index[cle]
		if !ok {
			if cle != r.Machine { // titre écrit par mirador (site, règle), pas un nom de machine
				titre = titreGroupeL(l, titre, cle)
			}
			i = len(d.Groupes)
			index[cle] = i
			d.Groupes = append(d.Groupes, groupeAlertes{Titre: titre, Lien: lien, Cle: cle, Ouvert: !d.Grand})
		}
		g := &d.Groupes[i]
		if !contientTexte(g.Gravites, r.Gravite) {
			g.Gravites = append(g.Gravites, r.Gravite)
		}
		v := vueAlerte{resumeAlerte: r, Prochain: c.prochainDe(r.Regle, t)}
		if m, ok := parNom[r.Machine]; ok && r.Machine != "" {
			v.Verif = c.verifMachineL(m, t, l)
		}
		if !d.Grand && n < maxCourbes && c.lecteur != nil {
			n++
			v.Courbe = c.courbeAlerteL(ctx, l, exprs[r.Regle], etiquettes[r.ID], r.Gravite, t, 6*time.Hour, 120, 28)
		}
		g.Alertes = append(g.Alertes, v)
	}
	if d.Grand {
		for i := range d.Groupes {
			d.Groupes[i].Resume = resumeGroupeL(l, d.Groupes[i].Alertes, d.Vue, sites)
		}
		if len(d.Groupes) > 0 {
			d.Groupes[0].Ouvert = true
		}
	}
	return d
}

// titreGroupeL : titre d'un groupe (« sans site », « Site Paris », libellé
// d'une règle) dans une langue.
func titreGroupeL(l i18n.Langue, titre, cle string) string {
	if l != i18n.EN {
		return titre
	}
	if s, ok := strings.CutPrefix(cle, "s:"); ok && s != "" {
		return i18n.Tf(l, "Site %s", s)
	}
	return i18n.Message(l, titre)
}

// resumeGroupe : « 271 machines · Paris 88, Lyon 71, + 12 sites » (vue par
// règle), « 48 machines » (vue par site).
func resumeGroupe(as []vueAlerte, vue string, sites map[string]string) string {
	return resumeGroupeL(i18n.FR, as, vue, sites)
}

// resumeGroupeL : resumeGroupe dans une langue.
func resumeGroupeL(lg i18n.Langue, as []vueAlerte, vue string, sites map[string]string) string {
	machines := map[string]bool{}
	parSite := map[string]int{}
	for _, a := range as {
		if a.Machine != "" && !machines[a.Machine] {
			machines[a.Machine] = true
			if s := sites[a.Machine]; s != "" {
				parSite[s]++
			}
		}
	}
	if len(machines) < 2 {
		return ""
	}
	r := i18n.Valeur(lg, nbMachines(len(machines)))
	if vue == "regle" && len(parSite) > 0 {
		cs := trierComptes(parSite)
		var l []string
		for i, x := range cs {
			if i == 2 {
				l = append(l, accorderTexteL(lg, i18n.Tf(lg, "+ %d site(s)", len(cs)-2)))
				break
			}
			l = append(l, x.Nom+" "+strconv.Itoa(x.N))
		}
		r += " · " + strings.Join(l, ", ")
	}
	return r
}

func contientTexte(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// decomposerRegle : partie gauche (la valeur suivie) et partie droite (le
// seuil) de la comparaison d'une règle, en passant « and / unless »
// (règles de modèle) et les parenthèses. Faux si la règle n'est pas une
// simple comparaison (ex. « a or b »).
func decomposerRegle(expr string) (parser.Expr, parser.Expr, bool) {
	if expr == "" {
		return nil, nil, false
	}
	e, err := alertes.AnalyserExpr(expr)
	if err != nil {
		return nil, nil, false
	}
	for {
		switch x := e.(type) {
		case *parser.ParenExpr:
			e = x.Expr
			continue
		case *parser.BinaryExpr:
			if x.Op == parser.LAND || x.Op == parser.LUNLESS {
				e = x.LHS
				continue
			}
			if x.Op.IsComparisonOperator() {
				return x.LHS, x.RHS, true
			}
		}
		return nil, nil, false
	}
}

// etiquettesOn : étiquettes du « on (…) » de la comparaison principale
// d'une règle (vide sans « on »).
func etiquettesOn(expr string) []string {
	e, err := alertes.AnalyserExpr(expr)
	if err != nil {
		return nil
	}
	for {
		switch x := e.(type) {
		case *parser.ParenExpr:
			e = x.Expr
			continue
		case *parser.BinaryExpr:
			if x.Op == parser.LAND || x.Op == parser.LUNLESS {
				e = x.LHS
				continue
			}
			if x.Op.IsComparisonOperator() && x.VectorMatching != nil && x.VectorMatching.On {
				return x.VectorMatching.MatchingLabels
			}
		}
		return nil
	}
}

// compatible : nombre d'étiquettes communes à la série et à l'alerte, ou
// -1 si l'une d'elles diffère.
func compatible(serie, alerte labels.Labels) int {
	n := 0
	ok := true
	serie.Range(func(l labels.Label) {
		if l.Name == labels.MetricName {
			return
		}
		if v := alerte.Get(l.Name); v != "" {
			if v != l.Value {
				ok = false
			}
			n++
		}
	})
	if !ok {
		return -1
	}
	return n
}

// courbeAlerte : valeur suivie sur la durée (90 points environ) et seuil,
// en SVG de la taille donnée.
func (c *Console) courbeAlerte(ctx context.Context, expr string, alerte labels.Labels, gravite string, t time.Time, duree time.Duration, largeur, hauteur float64) template.HTML {
	return c.courbeAlerteL(ctx, i18n.FR, expr, alerte, gravite, t, duree, largeur, hauteur)
}

// courbeAlerteL : courbeAlerte dans une langue (texte pour les lecteurs d'écran).
func (c *Console) courbeAlerteL(ctx context.Context, l i18n.Langue, expr string, alerte labels.Labels, gravite string, t time.Time, duree time.Duration, largeur, hauteur float64) template.HTML {
	ts, vs, seuil, aSeuil, ok := c.serieAlerte(ctx, expr, alerte, t, duree, 90)
	if !ok {
		return ""
	}
	return svgCourbeL(l, ts, vs, t.Add(-duree), t, seuil, aSeuil, gravite, largeur, hauteur)
}

// courbeAlerteJSON : mêmes données pour la grande courbe de la page d'une
// alerte, dessinée par graphes.js (axes, valeur au survol, seuil en
// pointillé, unité) au lieu d'un simple trait sans échelle (retour du 19/11).
//
// an : repères de la machine (SPEC § 189), sans la pastille « il y a 25 s »
// (la courbe d'une alerte terminée ne se met pas à jour).
func (c *Console) courbeAlerteJSON(ctx context.Context, expr, nom string, alerte labels.Labels, t time.Time, duree time.Duration, an *annotationsCourbe) string {
	ts, vs, seuil, aSeuil, ok := c.serieAlerte(ctx, expr, alerte, t, duree, 288)
	if !ok {
		return ""
	}
	d := jsonCourbe{Unite: uniteDeRegle(expr), Series: []jsonSerie{{Nom: nom}}}
	for i, v := range vs {
		d.X = append(d.X, ts[i]/1000)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			d.Series[0].V = append(d.Series[0].V, nil)
			continue
		}
		v := v
		d.Series[0].V = append(d.Series[0].V, &v)
	}
	if aSeuil && !math.IsNaN(seuil) && !math.IsInf(seuil, 0) {
		d.Seuil = &seuil
	}
	if an != nil && (len(an.Alertes) > 0 || len(an.Evenements) > 0) {
		copie := *an
		copie.Derniere = 0
		d.Annotations = &copie
	}
	b, err := json.Marshal(d)
	if err != nil {
		return ""
	}
	return string(b)
}

// uniteDeRegle : unité devinée d'après le nom de la métrique suivie.
// regleOuiNon : règle dont la valeur ne dit rien : sans comparaison
// (absent(), « unless », « or » de plusieurs conditions), ou comparée par
// == à un nombre (« … == 1 », « up == 0 » : la valeur est toujours ce
// nombre), ou à time() (la valeur est une date d'échéance). « != 0 » garde
// sa valeur (code de sortie d'une tâche). SPEC § 192.
func regleOuiNon(expr string) bool {
	e, err := alertes.AnalyserExpr(expr)
	if err != nil {
		return false // illisible : on montre la valeur plutôt que rien
	}
	for {
		switch x := e.(type) {
		case *parser.ParenExpr:
			e = x.Expr
			continue
		case *parser.BinaryExpr:
			if x.Op == parser.LAND || x.Op == parser.LUNLESS {
				e = x.LHS
				continue
			}
			if x.Op.IsComparisonOperator() {
				// « échéance < time() » : la valeur est une date (1,8 G
				// secondes), pas une mesure.
				if f, ok := x.RHS.(*parser.Call); ok && f.Func.Name == "time" {
					return true
				}
				_, nombre := x.RHS.(*parser.NumberLiteral)
				return nombre && x.Op == parser.EQLC
			}
		}
		return true // pas de comparaison : la règle dit seulement oui ou non
	}
}

// Unité de la valeur d'une alerte, pour l'historique (SPEC § 192). Une
// règle de modèle compare sa valeur à un paramètre du modèle
// (mirador_modele_parametre{modele=…, parametre=…}) : l'unité de ce
// paramètre est donc celle de la valeur, sans deviner. Sinon, seulement
// les noms de métriques sans ambiguïté (…_celsius, …_percent). Mieux vaut
// pas d'unité qu'une fausse (« 4 s » pour une charge).
var (
	reParamModele = regexp.MustCompile(`modele="([^"]+)"[^}]*parametre="([^"]+)"`)
	// unitesAffichees : unités des paramètres reprises telles quelles
	// (« jours » abrégé pour la traduction : « 3 j » → « 3 d »).
	unitesAffichees = map[string]string{"%": "%", "% du temps": "%", "°C": "°C", "ms": "ms", "Mbit/s": "Mbit/s",
		"Mo": "Mo", "jours": "j", "heures": "h"}
)

func uniteHistorique(expr string) string {
	if m := reParamModele.FindStringSubmatch(expr); m != nil {
		if mod := modeles.Trouver(m[1]); mod != nil {
			for _, p := range mod.Parametres {
				if p.Nom == m[2] {
					return unitesAffichees[p.Unite]
				}
			}
		}
		return ""
	}
	e := strings.ToLower(expr)
	switch {
	case strings.Contains(e, "_celsius") || strings.Contains(e, "temperature"):
		return "°C"
	case strings.Contains(e, "_percent"):
		return "%"
	}
	return ""
}

// valeurAvecUnite : « 92,3 % », « 71 °C », « 250 ms », « 14,7 ».
func valeurAvecUnite(v float64, unite string) string {
	if unite == "" {
		return valeurCourte(v)
	}
	return valeurCourte(v) + " " + unite
}

func uniteDeRegle(expr string) string {
	e := strings.ToLower(expr)
	switch {
	case strings.Contains(e, "celsius") || strings.Contains(e, "temperature"):
		return "celsius"
	case strings.Contains(e, "percent") || strings.Contains(e, "_pct") || strings.Contains(e, "* 100"):
		return "percent"
	case strings.Contains(e, "_bytes"):
		return "bytes"
	case strings.Contains(e, "_seconds") && !strings.Contains(e, "timestamp"):
		return "s"
	}
	return ""
}

// serieAlerte : la série suivie par la règle pour cette alerte (n points
// environ sur la durée) et son seuil.
func (c *Console) serieAlerte(ctx context.Context, expr string, alerte labels.Labels, t time.Time, duree time.Duration, n int) (ts []int64, vs []float64, seuil float64, aSeuil bool, ok bool) {
	lhs, rhs, ok := decomposerRegle(expr)
	if !ok || alerte.IsEmpty() {
		return nil, nil, 0, false, false
	}
	pas := (duree / time.Duration(n)).Truncate(time.Minute)
	if pas < time.Minute {
		pas = time.Minute
	}
	courbes, _, err := c.lecteur.Plage(ctx, lhs.String(), t.Add(-duree), t, pas)
	if err != nil {
		return nil, nil, 0, false, false
	}
	meilleur, score := -1, -1
	for i, cb := range courbes {
		if s := compatible(cb.Etiquettes, alerte); s > score {
			meilleur, score = i, s
		}
	}
	if meilleur < 0 || len(courbes[meilleur].V) < 2 {
		return nil, nil, 0, false, false
	}
	seuil, aSeuil = math.NaN(), false
	switch x := rhs.(type) {
	case *parser.NumberLiteral:
		seuil, aSeuil = x.Val, true
	default:
		// Seuil par machine (modèles : « > on (instance) group_left ()
		// mirador_modele_parametre{…} ») : seules les étiquettes du « on (…) »
		// comptent ; la série du seuil a job="mirador", l'alerte job="node"
		// (sans cela, aucun seuil trouvé, pas de pointillé : retour du 19/11).
		sur := etiquettesOn(expr)
		if ech, err := c.instant(ctx, rhs.String(), t); err == nil {
			s := -1
			for _, e := range ech {
				ls := e.Etiquettes
				if len(sur) > 0 {
					ls = ls.MatchLabels(true, sur...)
				}
				if k := compatible(ls, alerte); k > s {
					seuil, aSeuil, s = e.Valeur, true, k
				}
			}
		}
	}
	cb := courbes[meilleur]
	return cb.T, cb.V, seuil, aSeuil, true
}

// svgCourbe : courbe de la valeur, seuil en pointillé. Que des nombres et
// des couleurs fixes dans le SVG.
func svgCourbe(ts []int64, vs []float64, debut, fin time.Time, seuil float64, aSeuil bool, gravite string, l, h float64) template.HTML {
	return svgCourbeL(i18n.FR, ts, vs, debut, fin, seuil, aSeuil, gravite, l, h)
}

// svgCourbeL : svgCourbe dans une langue.
func svgCourbeL(lg i18n.Langue, ts []int64, vs []float64, debut, fin time.Time, seuil float64, aSeuil bool, gravite string, l, h float64) template.HTML {
	return svgCourbeEchelleL(lg, ts, vs, debut, fin, seuil, aSeuil, gravite, l, h, false)
}

// svgCourbeEchelleL : idem, dans une langue (texte pour les lecteurs
// d'écran) ; depuisZero : l'échelle part de 0 (temps de réponse des sondes,
// SPEC § 48).
func svgCourbeEchelleL(lg i18n.Langue, ts []int64, vs []float64, debut, fin time.Time, seuil float64, aSeuil bool, gravite string, l, h float64, depuisZero bool) template.HTML {
	const marge = 2.0
	mn, mx := math.Inf(1), math.Inf(-1)
	if depuisZero {
		mn = 0
	}
	for _, v := range vs {
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			mn, mx = math.Min(mn, v), math.Max(mx, v)
		}
	}
	if aSeuil && !math.IsNaN(seuil) && !math.IsInf(seuil, 0) {
		mn, mx = math.Min(mn, seuil), math.Max(mx, seuil)
	}
	if math.IsInf(mn, 0) {
		return ""
	}
	if mx == mn {
		mx, mn = mx+1, mn-1
	}
	d0, dt := debut.UnixMilli(), float64(fin.Sub(debut)/time.Millisecond)
	x := func(t int64) float64 { return float64(t-d0) / dt * l }
	y := func(v float64) float64 { return marge + (h-2*marge)*(1-(v-mn)/(mx-mn)) }
	var pts []string
	for i, v := range vs {
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x(ts[i]), y(v)))
		}
	}
	couleur := map[string]string{alertes.Critique: "var(--erreur)", alertes.Avertissement: "var(--attention)", "ok": "var(--ok)"}[gravite]
	if couleur == "" {
		couleur = "var(--info)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="courbe-alerte" width="%.0f" height="%.0f" viewBox="0 0 %.0f %.0f" preserveAspectRatio="none" role="img" aria-label="%s">`, l, h, l, h, i18n.T(lg, "Valeur suivie et seuil"))
	if aSeuil && !math.IsNaN(seuil) && !math.IsInf(seuil, 0) {
		fmt.Fprintf(&b, `<line x1="0" y1="%.1f" x2="%.0f" y2="%.1f" class="seuil"/>`, y(seuil), l, y(seuil))
	}
	fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="1.8" vector-effect="non-scaling-stroke" points="%s"/></svg>`, couleur, strings.Join(pts, " "))
	return template.HTML(b.String()) // #nosec G203 -- SVG fait de nombres formatés et de couleurs fixes, aucune donnée externe
}

// fragmentAlertes : bloc « en cours », rechargé toutes les 30 s.
func (c *Console) fragmentAlertes(q *req) {
	d := c.enCoursVueG(q.r.Context(), q.l, q.r.URL.Query().Get("vue"), q.r.URL.Query().Get("gravite"), q.t)
	c.gab(q.l).executer(q.w, 200, "alertes-fragment", Page{CSRF: q.s.CSRF, Admin: q.admin(), D: d})
}
