// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"maps"
	"math"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/crowdsec"
)

// Vue d'ensemble de CrowdSec (SPEC § 505) : la carte et les chiffres, ce qui
// mérite un coup d'œil, puis les classements. Tout vient de la copie locale.

// scenarioCS : nom court d'un scénario. L'auteur « crowdsecurity » est celui
// de presque tous : le nom entier reste dans la bulle d'aide.
func scenarioCS(s string) string {
	if strings.HasPrefix(s, "manual '") { // cscli ; celui fait depuis Mirador garde sa raison
		return "bannissement à la main"
	}
	return strings.TrimPrefix(s, "crowdsecurity/")
}

// ficheScenario : page publique d'un scénario de CrowdSec ; vide pour ceux
// écrits à la maison.
func ficheScenario(s string) string {
	nom, ok := strings.CutPrefix(s, "crowdsecurity/")
	if !ok || nom == "" || strings.HasSuffix(nom, "-browser-submission") || // écrit par CrowdSec lui-même, sans fiche
		strings.ContainsFunc(nom, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("-_.", r)
		}) {
		return ""
	}
	genre := "scenarios"
	if strings.HasPrefix(nom, "vpatch-") || strings.HasPrefix(nom, "crs-") {
		genre = "waf-rules"
	}
	return "https://app.crowdsec.net/hub/author/crowdsecurity/" + genre + "/" + nom
}

// constatCS : une phrase de « À regarder ».
type constatCS struct {
	Texte, Lien string
	Attention   bool
}

const (
	maxConstats   = 6
	seuilMuette   = 10 // alertes d'avant, pour qu'un silence étonne
	seuilHausse   = 20
	seuilNouveau  = 3
	seuilInsiste  = 10
	parClassement = 7
)

func (c *Console) vueCrowdsec(q *req, d *donneesCrowdsec) (err error) {
	ctx, s := q.r.Context(), c.opt.Crowdsec
	d.P, d.Periodes = periodeCrowdsec(q.r.URL.Query().Get("periode"), "24h"), periodesCrowdsec
	pas := int64(d.P.Duree/time.Second) / int64(d.P.N)
	debut := q.t.Unix() - pas*int64(d.P.N)
	f := crowdsec.Filtre{Debut: debut, Serveur: d.Serveur}
	if d.NbAlertes, d.NbIP, d.NbBannies, err = s.Total(ctx, f); err != nil {
		return err
	}
	// Des adresses, pas des bannissements : une adresse bannie par deux
	// scénarios, ou dans deux CrowdSec, compte une fois.
	vues, toutes := map[string]bool{}, map[string]bool{}
	for _, x := range s.Actives(q.t) {
		for i := range d.Etats {
			if cle := strconv.FormatInt(x.Serveur(), 10) + " " + x.Valeur; d.Etats[i].ID == x.Serveur() && !vues[cle] {
				vues[cle] = true
				d.Etats[i].Bannis++
			}
		}
		if d.Serveur == 0 || d.Serveur == x.Serveur() {
			toutes[x.Valeur] = true
		}
	}
	d.NbBannis = len(toutes)
	for i := range d.Etats {
		x := &d.Etats[i]
		if x.Bannis += x.Reste; d.Serveur == 0 || d.Serveur == x.ID {
			d.NbBannis += x.Reste
		}
		if d.Serveur == 0 && len(d.Etats) > 1 {
			if x.Alertes, _, _, err = s.Total(ctx, crowdsec.Filtre{Debut: debut, Serveur: x.ID}); err != nil {
				return err
			}
		}
	}
	d.Part = pctDe(int64(d.NbBannies), int64(d.NbAlertes))

	// La période d'avant ne compte que si mirador l'a gardée en entier.
	premiere, err := s.Premiere(ctx, crowdsec.Filtre{Serveur: d.Serveur, Simulees: true})
	if err != nil {
		return err
	}
	duree := time.Duration(pas*int64(d.P.N)) * time.Second
	avant := debut - int64(duree/time.Second)
	comparable := premiere > 0 && premiere <= avant
	if comparable {
		n, ip, _, err := s.Total(ctx, crowdsec.Filtre{Debut: avant, Fin: debut, Serveur: d.Serveur})
		if err != nil {
			return err
		}
		d.Ecarts = [3]string{ecartCS(q.l, d.NbAlertes, n), ecartCS(q.l, d.NbIP, ip)}
	}
	if err := c.friseCrowdsec(q, d, f, debut, pas); err != nil {
		return err
	}
	if err := c.classerCrowdsec(q, d, f); err != nil {
		return err
	}
	if d.Groupes, err = c.groupesCS(q, d, f, 0, parClassement); err != nil {
		return err
	}
	return c.constatsCrowdsec(q, d, debut, duree, comparable)
}

// ecartCS : « +12 % ». Vide : rien avant à comparer.
func ecartCS(l i18n.Langue, n, avant int) string {
	if avant == 0 {
		return ""
	}
	x := (n - avant) * 100 / avant
	switch {
	case x == 0:
		return i18n.T(l, "autant qu'avant")
	case x > 999:
		return i18n.Tf(l, "×%d", n/avant)
	case x > 0:
		return i18n.Tf(l, "+%d %%", x)
	}
	return i18n.Tf(l, "−%d %%", -x)
}

// friseCrowdsec : alertes dans le temps, et la barre la plus haute dite en toutes lettres.
func (c *Console) friseCrowdsec(q *req, d *donneesCrowdsec, f crowdsec.Filtre, debut, pas int64) error {
	tr, err := c.opt.Crowdsec.ParTranche(q.r.Context(), f, debut, pas, d.P.N)
	if err != nil {
		return err
	}
	compte := make([][3]int, len(tr))
	haut := 0
	for i, x := range tr {
		compte[i] = [3]int{x.Avec, x.Sans, 0}
		if x.Avec+x.Sans > tr[haut].Avec+tr[haut].Sans {
			haut = i
		}
	}
	lg := q.l
	d.Dessin = dessinerHistogramme(lg, compte, debut*1000, (debut+pas*int64(d.P.N))*1000, fuseau.Load())
	for i := range d.Dessin.Barres { // « ligne(s) » : mot des logs
		b := &d.Dessin.Barres[i]
		quand, _, _ := strings.Cut(b.Titre, deuxPointsOutils(lg))
		b.Titre = quand + deuxPointsOutils(lg) + accorderTexteL(lg, i18n.Tf(lg, "%d alerte(s)", b.N))
		if b.Autres > 0 {
			b.Titre += ", " + accorderTexteL(lg, i18n.Tf(lg, "%d avec bannissement", b.Autres))
		}
	}
	if n := tr[haut].Avec + tr[haut].Sans; n > 1 {
		quand, _, _ := strings.Cut(d.Dessin.Barres[haut].Titre, deuxPointsOutils(lg))
		d.Pic = i18n.Tf(lg, "au plus haut : %d, le %s", n, quand)
	}
	return nil
}

// classerCrowdsec : la carte et les classements.
func (c *Console) classerCrowdsec(q *req, d *donneesCrowdsec, f crowdsec.Filtre) error {
	s, ctx := c.opt.Crowdsec, q.r.Context()
	for _, x := range []struct {
		titre, genre, cle string
		nb                int
	}{{"Scénarios", "scenario", "scenario", parClassement}, {"Cibles", "cible", "cible", parClassement}, {"Pays", "pays", "pays", 300}, {"Hébergeurs", "reseau", "reseau", parClassement}, {"Vues par", "machine", "machine", parClassement}} {
		l, err := s.Classer(ctx, f, x.genre, x.nb)
		if err != nil {
			return err
		}
		if x.genre == "pays" && len(l) > 0 { // tous, pour la carte
			par := make(map[string]int, len(l))
			for _, r := range l {
				par[r.Nom] = r.N
			}
			d.Monde, d.NbPays = carteCS(q.l, par, c.maisonCarte(ctx)), len(par)
			l = l[:min(len(l), parClassement)]
		}
		k := classementCS{Titre: x.titre, Genre: x.genre}
		for _, r := range l {
			b := barreCS{Rang: r, Texte: r.Nom, Pct: max(1, pctDe(int64(r.N), int64(l[0].N))), Lien: d.lien(url.Values{"vue": {"alertes"}, "periode": {d.P.Cle}, x.cle: {r.Nom}})}
			switch x.genre {
			case "pays":
				b.Texte = libFlux(q.l, nomPaysOuCode(r.Nom))
			case "scenario":
				b.Texte = q.T(scenarioCS(r.Nom))
			}
			k.Lignes = append(k.Lignes, b)
		}
		if len(l) > 0 {
			d.Classements = append(d.Classements, k)
		}
	}
	return nil
}

// carteCS : teinte selon la racine du nombre (peu de pays, écarts modestes : le
// logarithme des flux bloqués les montrerait tous pareils), et pas de bulles
// l'une sur l'autre : les nombres sont aussi dans la liste des pays.
func carteCS(l i18n.Langue, par map[string]int, maison [2]float64) *carteTWVue {
	k := carteParPays(l, par, maison)
	plus := 1
	for _, n := range par {
		plus = max(plus, n)
	}
	for i := range k.Pays {
		if x := &k.Pays[i]; x.N > 0 {
			x.Niveau = min(5, 1+int(4*math.Sqrt(float64(x.N)/float64(plus))+0.5))
		}
	}
	var gardees []bulleFlux
	for _, b := range k.Bulles { // la plus grosse d'abord
		b.R = max(b.R, 5+4.8*float64(utf8.RuneCountInString(b.Texte))) // le nombre tient dedans (SPEC § 569)
		libre := math.Hypot(b.X-maison[0], b.Y-maison[1]) > b.R+6
		for _, g := range gardees {
			d := math.Hypot(b.X-g.X, b.Y-g.Y)
			libre = libre && d > b.R+g.R
			b.Serree = b.Serree || d < 1.9*(b.R+g.R) // ronds agrandis sur une petite carte
		}
		if libre {
			gardees = append(gardees, b)
		}
	}
	k.Bulles = gardees
	return k
}

// groupesCS : alertes rangées par adresse.
func (c *Console) groupesCS(q *req, d *donneesCrowdsec, f crowdsec.Filtre, saut, nb int) (out []groupeCS, err error) {
	l, err := c.opt.Crowdsec.ParAdresse(q.r.Context(), f, saut, nb)
	for _, g := range l {
		plus := max(0, len(g.Scenarios)-3)
		g.Scenarios = g.Scenarios[:len(g.Scenarios)-plus]
		// Le lien garde les filtres de la page : il ouvre les alertes comptées ici.
		v := url.Values{}
		if d.Vue == "alertes" {
			v = maps.Clone(q.r.URL.Query())
			v.Del("ranger")
			v.Del("page")
		}
		v.Set("vue", "alertes")
		v.Set("periode", d.P.Cle)
		v.Set("ip", g.Valeur)
		x := groupeCS{Groupe: g, Plus: plus, PageIP: adressePubliqueCS(g.Valeur), Lien: d.lien(v)}
		x.Actif, x.Mesure, _ = c.enCoursCS(g.Valeur, q.t)
		out = append(out, x)
	}
	return out, err
}

// constatsCrowdsec : ce qui sort de l'ordinaire, du plus grave au moins grave.
func (c *Console) constatsCrowdsec(q *req, d *donneesCrowdsec, debut int64, duree time.Duration, comparable bool) error {
	s, ctx := c.opt.Crowdsec, q.r.Context()
	dire := func(attention bool, v url.Values, texte string) {
		v.Set("vue", "alertes")
		if !v.Has("periode") {
			v.Set("periode", d.P.Cle)
		}
		if len(d.Constats) < maxConstats {
			d.Constats = append(d.Constats, constatCS{accorderTexteL(q.l, texte), d.lien(v), attention})
		}
	}
	var hausses []crowdsec.Ecart
	if comparable && !d.E.Silence { // tout est muet : déjà dit plus haut
		l, err := s.Comparer(ctx, crowdsec.Filtre{Serveur: d.Serveur}, "machine", debut, duree)
		if err != nil {
			return err
		}
		n, avant := 0, 0
		for _, x := range l {
			n, avant = n+x.N, avant+x.Avant
		}
		for _, x := range l {
			if x.N == 0 && x.Avant >= seuilMuette {
				dire(true, url.Values{"machine": {x.Nom}, "periode": {"90j"}}, q.Tf("%s ne signale plus rien, contre %d alertes sur la période d'avant. Son agent CrowdSec lit-il encore ses logs ?", x.Nom, x.Avant))
			}
			// Bien plus que les autres : une hausse partout est déjà dans les chiffres.
			if x.N >= seuilHausse && x.N >= 2*x.Avant && x.N*avant >= 2*x.Avant*n {
				hausses = append(hausses, x)
			}
		}
	}
	_, n, _, err := s.Total(ctx, crowdsec.Filtre{Debut: debut, Revenues: true, Serveur: d.Serveur})
	if err != nil {
		return err
	}
	if n > 0 {
		dire(true, url.Values{"revenues": {"1"}, "ranger": {"adresse"}}, q.Tf("Revenues après la fin d'un bannissement : %d adresse(s). Un bannissement plus long les tiendrait dehors.", n))
	}
	jamais, err := s.JamaisBannies(ctx, crowdsec.Filtre{Debut: debut, Serveur: d.Serveur}, seuilInsiste, 3)
	if err != nil {
		return err
	}
	for _, x := range jamais {
		if adressePubliqueCS(x.Nom) && s.Active(x.Nom, q.t) == nil && listeBlancheCS(d.E, x.Nom) == "" {
			dire(true, url.Values{"ip": {x.Nom}}, q.Tf("%s insiste : %d alertes, jamais bannie.", x.Nom, x.N))
		}
	}
	for _, x := range hausses {
		dire(false, url.Values{"machine": {x.Nom}}, q.Tf("%s : %d alertes, contre %d sur la période d'avant.", x.Nom, x.N, x.Avant))
	}
	if comparable {
		l, err := s.Comparer(ctx, crowdsec.Filtre{Serveur: d.Serveur}, "scenario", debut, duree)
		if err != nil {
			return err
		}
		for _, x := range l {
			if x.Avant == 0 && x.N >= seuilNouveau {
				dire(false, url.Values{"scenario": {x.Nom}}, q.Tf("Nouveau : %s, %d alertes. Pas vu sur la période d'avant.", q.T(scenarioCS(x.Nom)), x.N))
			}
		}
	}
	return nil
}

// listeBlancheCS : la liste blanche de CrowdSec qui contient cette adresse.
func listeBlancheCS(e crowdsec.Etat, ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	for _, l := range e.Listes {
		for _, x := range l.Lignes {
			if x.Valeur == ip {
				return l.Nom
			}
			if p, err := netip.ParsePrefix(x.Valeur); err == nil && p.Contains(a.Unmap()) {
				return l.Nom
			}
		}
	}
	return ""
}

// evenementCS : un événement d'une alerte, l'essentiel d'abord.
type evenementCS struct {
	Le          int64
	Titre, Code string // « GET /.env », « 404 »
	Cible       string
	Reste       []crowdsec.Info
}

// nomsInfosCS : noms de CrowdSec dits simplement.
var nomsInfosCS = map[string]string{"service": "Service", "log_type": "Type de log", "http_user_agent": "Navigateur", "http_verb": "Méthode", "http_status": "Code", "target_fqdn": "Site",
	"rule_name": "Règle", "datasource_path": "Fichier lu", "datasource_type": "Source", "machine": "Machine", "message": "Message", "msg": "Message"}

func suiteCS(l []crowdsec.Evenement) (out []evenementCS) {
	for _, e := range l {
		x := evenementCS{Le: e.Le}
		m := make(map[string]string, len(e.Infos))
		for _, i := range e.Infos {
			m[i.Cle] = i.Valeur
		}
		pris := map[string]bool{}
		prendre := func(cles ...string) string {
			for _, k := range cles {
				if m[k] != "" {
					pris[k] = true
					return m[k]
				}
			}
			return ""
		}
		if chemin := prendre("http_path", "uri", "target_uri"); chemin != "" {
			x.Titre = strings.TrimSpace(prendre("http_verb", "method") + " " + chemin)
			x.Code, x.Cible = prendre("http_status"), prendre("target_fqdn")
		} else if u := prendre("target_user", "username", "user"); u != "" {
			x.Titre, x.Cible = u, prendre("service")
		}
		for _, i := range e.Infos {
			if !pris[i.Cle] {
				if n := nomsInfosCS[i.Cle]; n != "" {
					i.Cle = n
				}
				x.Reste = append(x.Reste, i)
			}
		}
		out = append(out, x)
	}
	return out
}
