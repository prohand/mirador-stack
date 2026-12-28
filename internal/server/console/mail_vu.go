// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/messagerie"
)

// --- Vos serveurs vus d'Internet (SPEC § 475) -----------------------------------

type adresseVue struct {
	Adresse string
	P       dnspublic.Point
}

type portVu struct {
	Port string
	P    dnspublic.Point
	Fin  string // « 31/05/2027 »
}

type serveurVu struct {
	Nom      string
	Interne  bool
	Attente  bool // pas encore vérifié
	Adresses []adresseVue
	Ports    []portVu
}

// serveursVus : ce serveur, et ceux que ses domaines annoncent.
func (c *Console) serveursVus(ctx context.Context, d donneesMail, t time.Time) (out []serveurVu) {
	r := c.lireDNSPublic(ctx)
	hote := d.R.Hote()
	noms := []string{}
	if hote != "" {
		noms = append(noms, hote)
	}
	for _, x := range d.Domaines {
		for _, m := range strings.Split(x.Releve["MX"], ", ") {
			if _, vu := r.Serveurs[m]; vu && !slices.Contains(noms, m) {
				noms = append(noms, m)
			}
		}
	}
	for _, n := range noms {
		x, vu := r.Serveurs[n]
		v := serveurVu{Nom: n, Interne: x.Interne, Attente: !vu}
		for a, p := range x.Adresses {
			v.Adresses = append(v.Adresses, adresseVue{a, p})
		}
		slices.SortFunc(v.Adresses, func(a, b adresseVue) int { // IPv4 d'abord
			return cmp.Or(cmp.Compare(strings.Count(a.Adresse, ":"), strings.Count(b.Adresse, ":")), strings.Compare(a.Adresse, b.Adresse))
		})
		for _, p := range dnspublic.PortsMail {
			if y, lu := x.Ports[p]; lu {
				e := portVu{Port: p, P: y.Vue(t)}
				if y.Fin > 0 {
					e.Fin = time.Unix(y.Fin, 0).In(fuseau.Load()).Format("02/01/2006")
				}
				v.Ports = append(v.Ports, e)
			}
		}
		out = append(out, v)
	}
	return out
}

// Service d'un port, pour ceux qui ne les connaissent pas par cœur.
func (p portVu) Service() string {
	return map[string]string{"25": "réception", "465": "envoi", "993": "lecture (IMAP)"}[p.Port]
}

// --- Règles de tri d'une boîte (SPEC § 477) ---------------------------------------

type suiteMail struct{ Classe, Texte string }

func suitesMail(lg i18n.Langue, l []messagerie.Suite) (out []suiteMail) {
	for _, s := range l {
		x := suiteMail{Classe: "info"}
		switch s.Quoi {
		case messagerie.Transfere:
			x.Texte = i18n.Tf(lg, "transféré à %s", s.Detail)
		case messagerie.Jete:
			x.Classe, x.Texte = "attention", i18n.T(lg, "jeté")
		case messagerie.Renvoye:
			x.Classe, x.Texte = "attention", i18n.T(lg, "refusé, l'expéditeur est prévenu")
		case messagerie.Absence:
			x.Texte = i18n.Tf(lg, "réponse d'absence envoyée à %s", s.Detail)
		case messagerie.PasRange:
			x.Classe, x.Texte = "erreur", i18n.Tf(lg, "pas rangé : %s", s.Detail)
		default:
			continue
		}
		out = append(out, x)
	}
	return out
}

// ailleurs : transféré, jeté ou refusé par la boîte, donc pas dedans.
func ailleurs(l []messagerie.Suite) bool {
	return slices.ContainsFunc(l, func(s messagerie.Suite) bool {
		return s.Quoi == messagerie.Transfere || s.Quoi == messagerie.Jete || s.Quoi == messagerie.Renvoye
	})
}

// apresTri : le message a été accepté, mais il n'est pas dans la boîte.
func (b bilanMail) apresTri(lg i18n.Langue, l []messagerie.Suite) bilanMail {
	if b.Classe != "ok" {
		return b
	}
	for _, s := range l {
		switch s.Quoi {
		case messagerie.Transfere:
			b.Titre = i18n.Tf(lg, "Accepté, puis transféré à %s", s.Detail)
		case messagerie.Jete:
			b.Titre, b.Classe = i18n.T(lg, "Accepté, puis jeté par une règle de la boîte"), "attention"
		case messagerie.Renvoye:
			b.Titre, b.Classe = i18n.T(lg, "Refusé par une règle de la boîte"), "attention"
		default:
			continue
		}
		break
	}
	return b
}
