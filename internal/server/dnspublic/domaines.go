// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// États d'une protection.
const (
	OK        = "ok"
	Attention = "attention"
	Erreur    = "erreur"
	Inconnu   = ""
)

// Point : une protection, et ce qu'on en a lu (français, traduit à
// l'affichage). Detail : valeur lue dans le DNS.
type Point struct {
	Etat   string `json:"etat,omitempty"`
	Texte  string `json:"texte"`
	Detail string `json:"detail,omitempty"`
	Vu     int64  `json:"vu,omitempty"` // dernière réponse du DNS

	valeur string // lue dans le DNS, pour voir un changement
}

// Domaine : protections contre les faux mails.
type Domaine struct {
	SPF   Point `json:"spf"`
	DKIM  Point `json:"dkim"`
	DMARC Point `json:"dmarc"`
	// Livraison des mails (SPEC § 378) : facultatives.
	MTASTS Point `json:"mta_sts,omitzero"`
	TLSRPT Point `json:"tls_rpt,omitzero"`
	DANE   Point `json:"dane,omitzero"`
	DNSSEC Point `json:"dnssec,omitzero"`
	// CAA : qui peut créer un certificat (SPEC § 403), facultatif.
	CAA Point `json:"caa,omitzero"`
	// SansAccord : domaines des boîtes de rapports DMARC qui n'ont pas donné
	// leur accord (rapports.go).
	SansAccord []string `json:"sans_accord,omitempty"`
	// Autoconfig, Autodiscover : réglage automatique des logiciels de
	// messagerie (SPEC § 481) ; vides : le domaine n'arrive pas chez vous.
	Autoconfig   Point `json:"autoconfig,omitzero"`
	Autodiscover Point `json:"autodiscover,omitzero"`
	// Recoit : le domaine reçoit des mails (MX).
	Recoit bool `json:"recoit,omitempty"`
	// Releve : valeurs lues, pour voir un changement.
	Releve map[string]string `json:"releve,omitempty"`
	// Hotes : le domaine, ses sous-domaines, et leur adresse (SPEC § 470).
	Hotes       map[string]Hote `json:"hotes,omitempty"`
	EnTrop      int             `json:"en_trop,omitempty"` // noms pas lus, au-delà de la limite
	Changements []Changement    `json:"changements,omitempty"`
}

// points : toutes les protections, avec leur nom.
func (d *Domaine) points() []PointNomme {
	return []PointNomme{{"SPF", &d.SPF}, {"DKIM", &d.DKIM}, {"DMARC", &d.DMARC}, {"MTA-STS", &d.MTASTS}, {"TLS-RPT", &d.TLSRPT}, {"DANE", &d.DANE}, {"DNSSEC", &d.DNSSEC}, {"CAA", &d.CAA}}
}

// Points : toutes les protections, pour la page.
func (d Domaine) Points() []PointNomme { return d.points() }

// PointNomme : une protection et son nom.
type PointNomme struct {
	Nom string
	*Point
}

// Livraison : protections facultatives, pour la page ; toujours les quatre.
func (d Domaine) Livraison() (l []PointNomme) {
	for _, p := range d.points()[3:7] {
		if p.Texte == "" {
			p.Point = &Point{Texte: "pas vérifié"}
		}
		l = append(l, p)
	}
	return l
}

// garder : sans réponse du DNS, celle d'avant compte encore une semaine. Une
// panne d'un instant n'efface pas un point grave. muet : il en manque une.
func (d Domaine) garder(avant Domaine, t time.Time) (_ Domaine, muet bool) {
	vieux := avant.points()
	for i, x := range d.points() {
		if x.Texte != pasDeReponse {
			x.Vu = t.Unix()
			continue
		}
		muet = true
		if t.Sub(time.Unix(vieux[i].Vu, 0)) < gardeReponse {
			*x.Point = *vieux[i].Point
		}
	}
	return d, muet
}

// selecteursCourants : essayés quand la clé DKIM n'est pas connue par
// ailleurs (mailcow : « dkim », Microsoft 365, Google, OVH, Mailchimp…).
var selecteursCourants = []string{"dkim", "default", "mail", "google", "selector1", "selector2", "s1", "k1", "ovhmo-selector-1", "protonmail"}

const pasDeReponse = "pas de réponse du DNS"

// Textes relus pour proposer une correction (proposer.go).
const (
	spfAbsent        = "absent : n'importe quel serveur peut envoyer en votre nom"
	spfToutInternet  = "autorise tout Internet à envoyer en votre nom (« +all »)"
	spfNeDemandeRien = "ne demande rien (« ?all ») : finir par « ~all » ou « -all »"
	spfIncomplet     = "incomplet : finir par « ~all » ou « -all »"
	dmarcAbsent      = "absent : les faux mails en votre nom ne sont pas refusés"
	dmarcSurveille   = "surveille seulement (« p=none ») : passer à « quarantine » puis « reject »"
	dkimEnEssai      = "clé en mode essai (« t=y ») : les autres serveurs ignorent la signature"
)

func (s *Suivi) domaine(ctx context.Context, d string, cle Cle, avant Domaine, t time.Time) (r Domaine) {
	c, fin := context.WithTimeout(ctx, delaiDNS)
	mx, err := s.DNS.LookupMX(c, d+".")
	fin()
	// « MX . » (RFC 7505) : ce domaine ne reçoit rien.
	r.Recoit = err == nil && len(mx) > 0 && mx[0].Host != "." && mx[0].Host != ""
	mxMuet := err != nil && !absent(err)
	if mxMuet { // pas de réponse : comme la dernière fois
		r.Recoit = avant.Recoit
	}
	r.SPF = s.spf(ctx, d)
	ns, nsMuet := s.serveursDe(ctx, d)
	var serveurs []string
	for _, x := range mx {
		if h := strings.ToLower(strings.TrimSuffix(x.Host, ".")); h != "" && !slices.Contains(serveurs, h) {
			serveurs = append(serveurs, h)
		}
	}
	slices.Sort(serveurs)
	if mxMuet && r.SPF.Texte == pasDeReponse { // DNS en panne : inutile d'attendre les douze autres
		for _, x := range r.points() {
			*x.Point = Point{Texte: pasDeReponse}
		}
		return r.comparer(avant, []releve{{"NS", ns, nsMuet}, {"MX", "", true}}, t)
	}
	r.DMARC = s.dmarc(ctx, d)
	r.SansAccord = s.sansAccord(ctx, d, r.DMARC)
	if r.DKIM = s.dkim(ctx, d, cle, avant.DKIM, r.Recoit); mxMuet && r.DKIM.Etat == Inconnu {
		r.DKIM = Point{Texte: pasDeReponse}
	}
	if mxMuet {
		r.MTASTS, r.TLSRPT, r.DANE = Point{Texte: pasDeReponse}, Point{Texte: pasDeReponse}, Point{Texte: pasDeReponse}
	} else if r.Recoit {
		r.MTASTS, r.TLSRPT, r.DANE = s.mtaSTS(ctx, d, serveurs), s.tlsRPT(ctx, d), s.dane(ctx, serveurs)
	}
	r.DNSSEC, r.CAA = s.dnssec(ctx, d), s.caa(ctx, d)
	return r.comparer(avant, []releve{{"NS", ns, nsMuet}, {"MX", strings.Join(serveurs, ", "), mxMuet}}, t)
}

// serveursDe : serveurs DNS du domaine (ceux du domaine principal), triés :
// ils arrivent dans un ordre quelconque. muet : pas de réponse, ou réponse
// vide (un domaine en a toujours).
func (s *Suivi) serveursDe(ctx context.Context, d string) (liste string, muet bool) {
	if p, err := publicsuffix.EffectiveTLDPlusOne(d); err == nil {
		d = p
	}
	ctx, fin := context.WithTimeout(ctx, delaiDNS)
	defer fin()
	l, err := s.DNS.LookupNS(ctx, d+".")
	var noms []string
	for _, x := range l {
		if h := strings.ToLower(strings.TrimSuffix(x.Host, ".")); h != "" && !slices.Contains(noms, h) {
			noms = append(noms, h)
		}
	}
	slices.Sort(noms)
	return strings.Join(noms, ", "), err != nil || len(noms) == 0
}

// ServeursDNS : dernière liste lue ; vide : pas encore.
func (d Domaine) ServeursDNS() string { return d.Releve["NS"] }

func debute(l []string, mot string) (out []string) {
	for _, x := range l {
		x = strings.TrimSpace(x)
		if len(x) >= len(mot) && strings.EqualFold(x[:len(mot)], mot) && (len(x) == len(mot) || strings.ContainsRune(" ;", rune(x[len(mot)]))) {
			out = append(out, x)
		}
	}
	slices.Sort(out) // le DNS les donne dans un ordre qui change
	return out
}

func (s *Suivi) spf(ctx context.Context, d string) Point {
	brut, err := s.txt(ctx, d)
	if err != nil {
		return Point{Texte: pasDeReponse}
	}
	l := debute(brut, "v=spf1")
	switch len(l) {
	case 0:
		return Point{Etat: Attention, Texte: spfAbsent}
	case 1:
	default:
		return Point{Etat: Attention, Texte: "écrit deux fois : aucun des deux ne compte", Detail: couper(strings.Join(l, " | "), 300), valeur: strings.Join(l, " | ")}
	}
	p := Point{Etat: OK, Texte: "en place", Detail: couper(l[0], 300), valeur: l[0]}
	n := 0
	fin, err := s.suivreSPF(ctx, l[0], &n, 0)
	switch {
	case n > maxQuestionsSPF:
		p.Etat, p.Texte = Attention, "plus de 10 recherches DNS : les autres serveurs l'ignorent"
	case errors.Is(err, errSPFCasse):
		p.Etat, p.Texte = Attention, "une règle incluse n'existe pas ou est en double : les autres serveurs ignorent tout"
	case errors.Is(err, errSPFEcrit):
		p.Etat, p.Texte = Attention, "mal écrit, ou une règle incluse l'est : les autres serveurs ignorent tout"
	case errors.Is(err, errSPFMacro):
		p.Etat, p.Texte = Inconnu, "dépend de l'expéditeur : à vérifier à la main"
	case err != nil:
		return Point{Texte: pasDeReponse, Detail: p.Detail}
	case fin == '+':
		p.Etat, p.Texte = Erreur, spfToutInternet
	case fin == '?':
		p.Etat, p.Texte = Attention, spfNeDemandeRien
	case fin == 0:
		p.Etat, p.Texte = Attention, spfIncomplet
	}
	return p
}

// maxQuestionsSPF : au-delà, la règle est en erreur (RFC 7208 § 4.6.4).
const maxQuestionsSPF = 10

var (
	// errSPFCasse : règle incluse absente ou en double ; toute la règle est
	// en erreur (RFC 7208 § 5.2 et 6.1).
	errSPFCasse = errors.New("règle incluse absente")
	errSPFEcrit = errors.New("règle mal écrite")
	errSPFMacro = errors.New("macro") // dépend de l'expéditeur
)

// suivreSPF : signe devant « all » (0 : absent), et nombre de recherches DNS
// demandées, règles incluses comprises. Autre erreur que les deux ci-dessus :
// le DNS n'a pas répondu.
func (s *Suivi) suivreSPF(ctx context.Context, regle string, n *int, profondeur int) (signe byte, err error) {
	suivre := func(d string) (byte, error) {
		if *n > maxQuestionsSPF || profondeur > maxQuestionsSPF {
			return 0, nil
		}
		if strings.Contains(d, "%") {
			return 0, errSPFMacro
		}
		l, err := s.txt(ctx, strings.TrimSuffix(d, "."))
		if err != nil {
			return 0, err
		}
		if l = debute(l, "v=spf1"); len(l) != 1 {
			return 0, errSPFCasse
		}
		return s.suivreSPF(ctx, l[0], n, profondeur+1)
	}
	redirige, mots := "", strings.Fields(strings.ToLower(regle))[1:]
	if slices.ContainsFunc(mots, func(m string) bool { return !motSPF(m) }) { // même après « all »
		return 0, errSPFEcrit
	}
	for _, m := range mots {
		q := byte('+')
		if strings.ContainsRune("+-~?", rune(m[0])) {
			q, m = m[0], m[1:]
		}
		nom, _, _ := strings.Cut(strings.Replace(m, "/", ":", 1), ":")
		switch {
		case m == "all": // ce qui suit ne compte pas
			return q, nil
		case strings.HasPrefix(m, "include:"):
			*n++
			if _, err := suivre(m[len("include:"):]); err != nil && !errors.Is(err, errSPFMacro) {
				return 0, err
			}
		case nom == "a" || nom == "mx" || nom == "ptr" || nom == "exists":
			*n++
		case strings.HasPrefix(m, "redirect="):
			redirige = m[len("redirect="):]
		}
	}
	if redirige == "" {
		return 0, nil
	}
	*n++
	return suivre(redirige)
}

// motSPF : ce mot s'écrit-il ainsi (RFC 7208 § 4.6.1) ? Un seul de travers, et
// toute la règle est en erreur.
func motSPF(m string) bool {
	if strings.ContainsRune("+-~?", rune(m[0])) {
		m = m[1:]
	}
	nom, valeur, avec := strings.Cut(m, ":")
	if i := strings.IndexByte(nom, '='); i > 0 { // redirect=, exp=, ou autre
		return true
	}
	seul, _, _ := strings.Cut(nom, "/")
	switch nom {
	case "all":
		return !avec
	case "include", "exists":
		return valeur != ""
	case "ip4", "ip6":
		a, err := netip.ParseAddr(valeur)
		if p, err2 := netip.ParsePrefix(valeur); err2 == nil {
			a, err = p.Addr(), nil
		}
		return err == nil && a.Is4() == (nom == "ip4")
	}
	return seul == "a" || seul == "mx" || seul == "ptr"
}

func (s *Suivi) dmarc(ctx context.Context, d string) Point {
	brut, err := s.txt(ctx, "_dmarc."+d)
	if err != nil {
		return Point{Texte: pasDeReponse}
	}
	l, politique := debute(brut, "v=DMARC1"), "p"
	if len(l) == 0 {
		// Sous-domaine : la règle du domaine principal vaut pour lui.
		if p, err := publicsuffix.EffectiveTLDPlusOne(d); err == nil && p != d {
			if brut, err = s.txt(ctx, "_dmarc."+p); err != nil {
				return Point{Texte: pasDeReponse}
			}
			l, politique = debute(brut, "v=DMARC1"), "sp"
		}
	}
	if len(l) > 1 { // en ajouter une troisième n'arrangerait rien
		return Point{Etat: Attention, Texte: "écrit deux fois : aucun des deux ne compte", Detail: couper(strings.Join(l, " | "), 300), valeur: strings.Join(l, " | ")}
	}
	if len(l) == 0 {
		return Point{Etat: Attention, Texte: dmarcAbsent}
	}
	v := map[string]string{}
	for _, m := range strings.Split(l[0], ";") {
		if k, x, ok := strings.Cut(m, "="); ok {
			v[strings.ToLower(strings.TrimSpace(k))] = strings.ToLower(strings.TrimSpace(x))
		}
	}
	if v[politique] == "" {
		politique = "p"
	}
	p := Point{Detail: couper(l[0], 300), valeur: l[0]}
	switch v[politique] {
	case "reject":
		p.Etat, p.Texte = OK, "les faux mails sont refusés"
	case "quarantine":
		p.Etat, p.Texte = OK, "les faux mails vont dans les indésirables"
	default:
		p.Etat, p.Texte = Attention, dmarcSurveille
		return p
	}
	switch part, err := strconv.Atoi(v["pct"]); {
	case v["t"] == "y" || err == nil && part <= 0:
		p.Etat, p.Texte = Attention, "en essai (« t=y » ou « pct=0 ») : les faux mails passent encore"
	case err == nil && part < 100:
		p.Etat, p.Texte = Attention, "ne vaut que pour une partie des faux mails (« pct ») : passer à 100"
	}
	return p
}

func (s *Suivi) dkim(ctx context.Context, d string, cle Cle, avant Point, recoit bool) Point {
	type lue struct {
		p             string
		essai, retire bool // « t=y » : signature ignorée ; « p= » vide
	}
	lire := func(sel string) (c lue, vue bool, err error) {
		l, err := s.txt(ctx, sel+"._domainkey."+d)
		if err != nil {
			return c, false, err
		}
		for _, x := range l {
			c, vue = lue{}, false
			for _, m := range strings.Split(x, ";") {
				k, v, ok := strings.Cut(m, "=")
				if !ok {
					continue
				}
				switch v = strings.Join(strings.Fields(v), ""); strings.TrimSpace(k) {
				case "p":
					c.p, c.retire, vue = v, v == "", true
				case "t":
					c.essai = slices.Contains(strings.Split(strings.ToLower(v), ":"), "y")
				}
			}
			if vue && !c.retire {
				return c, true, nil
			}
		}
		return c, vue, nil
	}
	if cle.Publique != "" {
		v, ok, err := lire(cle.Selecteur)
		p := Point{Detail: cle.Selecteur + "._domainkey." + d, valeur: v.p}
		switch {
		case err != nil:
			p.Texte = pasDeReponse
		case !ok:
			p.Etat, p.Texte = Attention, "clé du serveur de messagerie absente du DNS"
		case v.retire:
			p.Etat, p.Texte = Erreur, "clé retirée dans le DNS (« p= » vide) : signatures refusées"
		case v.p != strings.Join(strings.Fields(cle.Publique), ""):
			p.Etat, p.Texte = Erreur, "la clé du DNS n'est pas celle du serveur de messagerie : signatures refusées"
		case v.essai:
			p.Etat, p.Texte = Attention, dkimEnEssai
		default:
			p.Etat, p.Texte = OK, "clé publiée, la même que sur le serveur"
		}
		return p
	}
	// Celui trouvé la dernière fois d'abord : s'il ne répond pas, un autre
	// ferait croire à un changement.
	noms := slices.Clone(selecteursCourants)
	connu, ok := strings.CutSuffix(avant.Detail, "._domainkey."+d)
	if ok {
		noms = append([]string{connu}, slices.DeleteFunc(noms, func(x string) bool { return x == connu })...)
	}
	muet := false
	for _, sel := range noms {
		v, vue, err := lire(sel)
		if err != nil && ok && sel == connu {
			return Point{Texte: pasDeReponse}
		}
		if vue && !v.retire {
			p := Point{Etat: OK, Texte: "clé publiée", Detail: sel + "._domainkey." + d, valeur: v.p}
			if v.essai {
				p.Etat, p.Texte = Attention, dkimEnEssai
			}
			return p
		}
		muet = muet || err != nil
	}
	switch {
	case muet:
		return Point{Texte: pasDeReponse}
	case !recoit:
		return Point{Texte: "pas de messagerie sur ce domaine"}
	}
	return Point{Texte: "aucune clé aux noms courants : à vérifier chez votre hébergeur de mails"}
}

// Faibles : protections à corriger, la plus grave donne la gravité.
func (d Domaine) Faibles(sauf func(PointNomme) bool) (gravite string, l []string) {
	for _, x := range d.points() {
		if x.Point == &d.CAA || sauf != nil && sauf(x) { // CAA : certificats, pas mails
			continue
		}
		switch x.Etat {
		case Erreur:
			gravite = Erreur
		case Attention:
			if gravite == "" {
				gravite = Attention
			}
		default:
			continue
		}
		l = append(l, x.Nom)
	}
	return gravite, l
}
