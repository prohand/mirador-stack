// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"slices"
	"strings"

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
}

// Domaine : protections contre les faux mails.
type Domaine struct {
	SPF   Point `json:"spf"`
	DKIM  Point `json:"dkim"`
	DMARC Point `json:"dmarc"`
	// Recoit : le domaine reçoit des mails (MX).
	Recoit bool `json:"recoit,omitempty"`
}

// selecteursCourants : essayés quand la clé DKIM n'est pas connue par
// ailleurs (mailcow : « dkim », Microsoft 365, Google, OVH, Mailchimp…).
var selecteursCourants = []string{"dkim", "default", "mail", "google", "selector1", "selector2", "s1", "k1", "ovhmo-selector-1", "protonmail"}

const pasDeReponse = "pas de réponse du DNS"

func (s *Suivi) domaine(ctx context.Context, d string, cle Cle) (r Domaine) {
	c, fin := context.WithTimeout(ctx, delaiDNS)
	mx, err := s.DNS.LookupMX(c, d+".")
	fin()
	// « MX . » (RFC 7505) : ce domaine ne reçoit rien.
	r.Recoit = err == nil && len(mx) > 0 && mx[0].Host != "." && mx[0].Host != ""
	r.SPF = s.spf(ctx, d)
	r.DMARC = s.dmarc(ctx, d)
	r.DKIM = s.dkim(ctx, d, cle, r.Recoit)
	return r
}

func debute(l []string, mot string) (out []string) {
	for _, x := range l {
		x = strings.TrimSpace(x)
		if len(x) >= len(mot) && strings.EqualFold(x[:len(mot)], mot) && (len(x) == len(mot) || strings.ContainsRune(" ;", rune(x[len(mot)]))) {
			out = append(out, x)
		}
	}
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
		return Point{Etat: Attention, Texte: "absent : n'importe quel serveur peut envoyer en votre nom"}
	case 1:
	default:
		return Point{Etat: Attention, Texte: "écrit deux fois : aucun des deux ne compte", Detail: couper(strings.Join(l, " | "), 300)}
	}
	p := Point{Etat: OK, Texte: "en place", Detail: couper(l[0], 300)}
	n := 0
	fin, complet := s.suivreSPF(ctx, l[0], &n, 0)
	switch {
	case !complet:
		return Point{Texte: pasDeReponse, Detail: p.Detail}
	case n > maxQuestionsSPF:
		p.Etat, p.Texte = Attention, "plus de 10 recherches DNS : les autres serveurs l'ignorent"
	case fin == '+':
		p.Etat, p.Texte = Erreur, "autorise tout Internet à envoyer en votre nom (« +all »)"
	case fin == '?':
		p.Etat, p.Texte = Attention, "ne demande rien (« ?all ») : finir par « ~all » ou « -all »"
	case fin == 0:
		p.Etat, p.Texte = Attention, "incomplet : finir par « ~all » ou « -all »"
	}
	return p
}

// maxQuestionsSPF : au-delà, la règle est en erreur (RFC 7208 § 4.6.4).
const maxQuestionsSPF = 10

// suivreSPF : signe devant « all » (0 : absent), et nombre de recherches DNS
// demandées, règles incluses comprises. complet faux : le DNS n'a pas répondu.
func (s *Suivi) suivreSPF(ctx context.Context, regle string, n *int, profondeur int) (signe byte, complet bool) {
	suivre := func(d string) (byte, bool) {
		if *n > maxQuestionsSPF || profondeur > maxQuestionsSPF || strings.Contains(d, "%") { // macro : dépend de l'expéditeur
			return 0, true
		}
		l, err := s.txt(ctx, strings.TrimSuffix(d, "."))
		if err != nil {
			return 0, false
		}
		if l = debute(l, "v=spf1"); len(l) != 1 {
			return 0, true
		}
		return s.suivreSPF(ctx, l[0], n, profondeur+1)
	}
	redirige := ""
	for _, m := range strings.Fields(strings.ToLower(regle))[1:] {
		q := byte('+')
		if strings.ContainsRune("+-~?", rune(m[0])) {
			q, m = m[0], m[1:]
		}
		nom, _, _ := strings.Cut(strings.Replace(m, "/", ":", 1), ":")
		switch {
		case m == "all": // ce qui suit ne compte pas
			return q, true
		case strings.HasPrefix(m, "include:"):
			*n++
			if _, ok := suivre(m[len("include:"):]); !ok {
				return 0, false
			}
		case nom == "a" || nom == "mx" || nom == "ptr" || nom == "exists":
			*n++
		case strings.HasPrefix(m, "redirect="):
			redirige = m[len("redirect="):]
		}
	}
	if redirige == "" {
		return 0, true
	}
	*n++
	return suivre(redirige)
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
	if len(l) != 1 {
		return Point{Etat: Attention, Texte: "absent : les faux mails en votre nom ne sont pas refusés"}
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
	p := Point{Detail: couper(l[0], 300)}
	switch v[politique] {
	case "reject":
		p.Etat, p.Texte = OK, "les faux mails sont refusés"
	case "quarantine":
		p.Etat, p.Texte = OK, "les faux mails vont dans les indésirables"
	default:
		p.Etat, p.Texte = Attention, "surveille seulement (« p=none ») : passer à « quarantine » puis « reject »"
	}
	return p
}

func (s *Suivi) dkim(ctx context.Context, d string, cle Cle, recoit bool) Point {
	lire := func(sel string) (string, bool, error) {
		l, err := s.txt(ctx, sel+"._domainkey."+d)
		if err != nil {
			return "", false, err
		}
		for _, x := range l {
			for _, m := range strings.Split(x, ";") {
				if k, v, ok := strings.Cut(m, "="); ok && strings.TrimSpace(k) == "p" {
					if v = strings.Join(strings.Fields(v), ""); v != "" { // vide : clé retirée
						return v, true, nil
					}
				}
			}
		}
		return "", false, nil
	}
	if cle.Publique != "" {
		v, ok, err := lire(cle.Selecteur)
		p := Point{Detail: cle.Selecteur + "._domainkey." + d}
		switch {
		case err != nil:
			p.Texte = pasDeReponse
		case !ok:
			p.Etat, p.Texte = Attention, "clé de mailcow absente du DNS"
		case v != strings.Join(strings.Fields(cle.Publique), ""):
			p.Etat, p.Texte = Erreur, "la clé du DNS n'est pas celle de mailcow : signatures refusées"
		default:
			p.Etat, p.Texte = OK, "clé publiée, la même que dans mailcow"
		}
		return p
	}
	muet := false
	for _, sel := range slices.Clone(selecteursCourants) {
		_, ok, err := lire(sel)
		if ok {
			return Point{Etat: OK, Texte: "clé publiée", Detail: sel + "._domainkey." + d}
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
func (d Domaine) Faibles() (gravite string, l []string) {
	for _, x := range []struct {
		nom string
		p   Point
	}{{"SPF", d.SPF}, {"DKIM", d.DKIM}, {"DMARC", d.DMARC}} {
		switch x.p.Etat {
		case Erreur:
			gravite = Erreur
		case Attention:
			if gravite == "" {
				gravite = Attention
			}
		default:
			continue
		}
		l = append(l, x.nom)
	}
	return gravite, l
}
