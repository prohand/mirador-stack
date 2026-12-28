// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"slices"
	"strings"
	"time"
)

// Adresses qui envoient vraiment vos mails (SPEC § 480), et réglage
// automatique des logiciels de messagerie (§ 481).

const (
	autoAbsent   = "absent (facultatif)"
	autoAilleurs = "mène à un autre serveur"
)

// Principal : nom du serveur réglé dans Messagerie ; le premier s'il y en a
// plusieurs.
func (r Resultats) Principal() (nom string) {
	for n, x := range r.Serveurs {
		if x.Regle && (nom == "" || n < nom) {
			nom = n
		}
	}
	return nom
}

// envoi : nom inverse des adresses que les rapports DMARC ont vues, sauf celles
// des serveurs, déjà vérifiées.
func (s *Suivi) envoi(ctx context.Context, serveurs map[string]ServeurMail, avant map[string]Point, t time.Time) (out map[string]Point, muet bool) {
	if s.Envoi == nil || s.Inverse == nil {
		return nil, false
	}
	for _, a := range s.Envoi(ctx) {
		deja := false
		for _, x := range serveurs {
			_, vu := x.Adresses[a]
			deja = deja || vu
		}
		if deja {
			continue
		}
		p := s.inverse(ctx, "", a)
		switch {
		case p.Texte == pasDeReponse:
			muet = true
			if v := avant[a]; t.Sub(time.Unix(v.Vu, 0)) < gardeReponse {
				p = v
			}
		case p.Etat == Inconnu: // un nom, et il revient à l'adresse : c'est ce qu'il faut
			p.Etat, p.Texte, p.Vu = OK, "valable", t.Unix()
		default:
			p.Vu = t.Unix()
		}
		if out == nil {
			out = map[string]Point{}
		}
		out[a] = p
	}
	return out, muet
}

// reglageAuto : « autoconfig » (Thunderbird) et « autodiscover » (Outlook,
// téléphones) d'un domaine qui reçoit ses mails chez vous. Le DNS seulement :
// les sites ne sont pas ouverts.
func (s *Suivi) reglageAuto(ctx context.Context, d string, x, avant Domaine, serveurs map[string]ServeurMail, t time.Time) (conf, decouvre Point, muet bool) {
	chezVous := false
	for _, m := range strings.Split(x.Releve["MX"], ", ") {
		_, vu := serveurs[m]
		chezVous = chezVous || vu
	}
	if !x.Recoit || !chezVous {
		return conf, decouvre, false
	}
	voir := func(nom string, vieux Point) Point {
		h, existe, silence := s.lireHote(ctx, nom+"."+d, t)
		p := Point{Vu: t.Unix(), Detail: strings.Join(h.Adresses, ", ")}
		switch {
		case silence:
			muet = true
			if t.Sub(time.Unix(vieux.Vu, 0)) < gardeReponse {
				return vieux
			}
			return Point{Texte: pasDeReponse}
		case !existe:
			p.Texte = autoAbsent
		case h.Interne:
			p.Texte = "adresse privée vue d'ici : pas vérifié"
		case slices.ContainsFunc(h.Adresses, func(a string) bool { return aServeur(serveurs, a) }):
			p.Etat, p.Texte = OK, "mène à votre serveur"
		default:
			p.Texte = autoAilleurs
		}
		return p
	}
	conf, decouvre = voir("autoconfig", avant.Autoconfig), voir("autodiscover", avant.Autodiscover)
	if decouvre.Texte == autoAbsent { // l'autre façon de le dire
		c, fin := context.WithTimeout(ctx, delaiDNS)
		_, l, err := s.DNS.LookupSRV(c, "autodiscover", "tcp", d+".")
		fin()
		if err == nil && len(l) > 0 && strings.Trim(l[0].Target, ".") != "" {
			decouvre.Etat, decouvre.Texte, decouvre.Detail = OK, "écrit dans le DNS (SRV)", couper(strings.TrimSuffix(l[0].Target, "."), 253)
		}
	}
	return conf, decouvre, muet
}

func aServeur(serveurs map[string]ServeurMail, a string) bool {
	for _, x := range serveurs {
		if _, vu := x.Adresses[a]; vu {
			return true
		}
	}
	return false
}

// LignesAuto : ce qu'il manque dans le DNS du domaine. serveur : nom du
// serveur de messagerie.
func (d Domaine) LignesAuto(nom, serveur string) (l []Ligne) {
	if serveur == "" {
		return nil
	}
	for _, x := range []struct {
		nom string
		p   Point
	}{{"autoconfig.", d.Autoconfig}, {"autodiscover.", d.Autodiscover}} {
		if x.p.Texte == autoAbsent {
			l = append(l, Ligne{Nom: x.nom + nom, Type: "CNAME", Valeur: serveur})
		}
	}
	return l
}
