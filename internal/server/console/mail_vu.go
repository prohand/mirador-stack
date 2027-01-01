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

// reglageAuto d'un domaine (SPEC § 481).
type reglageAuto struct {
	Domaine                  string
	Autoconfig, Autodiscover dnspublic.Point
	Lignes                   []dnspublic.Ligne
}

// vuInternet : l'onglet État, d'après la dernière lecture du DNS.
func (c *Console) vuInternet(ctx context.Context, d *donneesMail, t time.Time) {
	r := c.lireDNSPublic(ctx)
	d.V = serveursVus(r, *d, t)
	if len(d.V) == 0 {
		return
	}
	for a, p := range r.Envoi {
		d.Envoi = append(d.Envoi, adresseVue{a, p})
	}
	rangerAdresses(d.Envoi)
	for _, x := range d.Domaines {
		if x.Autoconfig.Texte == "" && x.Autodiscover.Texte == "" { // pas chez vous, ou pas encore lu
			continue
		}
		d.Auto = append(d.Auto, reglageAuto{x.Nom, x.Autoconfig, x.Autodiscover, x.LignesAuto(x.Nom, d.V[0].Nom)})
	}
}

// lireEtatMail : ce que montre l'onglet État.
func (c *Console) lireEtatMail(ctx context.Context, d *donneesMail, t time.Time) {
	for _, x := range d.E.Conteneurs {
		if x.Etat != "running" {
			d.Arretes++
		}
	}
	d.Domaines = c.domainesMail(ctx, d.E)
	c.vuInternet(ctx, d, t)
}

// pastilleEtatMail : le chiffre de l'onglet État. Conteneurs arrêtés, noms
// inverses et certificats d'abord ; la mise à jour seule reste en bleu (SPEC § 596).
func pastilleEtatMail(d donneesMail, l i18n.Langue) (p pastilleOnglet) {
	corriger, revoir := 0, 0
	compter := func(x dnspublic.Point) {
		switch x.Etat {
		case dnspublic.Erreur:
			corriger++
		case dnspublic.Attention:
			revoir++
		}
	}
	for _, s := range d.V {
		if !s.Attente && !s.Interne && len(s.Adresses) == 0 {
			revoir++ // aucune adresse dans le DNS
		}
		for _, a := range s.Adresses {
			compter(a.P)
		}
		for _, x := range s.Ports {
			compter(x.P)
		}
	}
	for _, a := range d.Envoi {
		compter(a.P)
	}
	p.ajouter(d.Arretes, true, accorderTexteL(l, i18n.Tf(l, "%d conteneur(s) arrêté(s)", d.Arretes)))
	p.ajouter(corriger, true, i18n.Tf(l, "%d à corriger", corriger))
	p.ajouter(revoir, false, i18n.Tf(l, "%d à revoir", revoir))
	if d.E.Retard() {
		seule := p.N == 0
		p.ajouter(1, false, i18n.T(l, "Mise à jour disponible"))
		if seule {
			p.Classe = "info"
		}
	}
	return p
}

func rangerAdresses(l []adresseVue) { // IPv4 d'abord
	slices.SortFunc(l, func(a, b adresseVue) int {
		return cmp.Or(cmp.Compare(strings.Count(a.Adresse, ":"), strings.Count(b.Adresse, ":")), strings.Compare(a.Adresse, b.Adresse))
	})
}

// serveursVus : ce serveur, et ceux que ses domaines annoncent.
func serveursVus(r dnspublic.Resultats, d donneesMail, t time.Time) (out []serveurVu) {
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
		rangerAdresses(v.Adresses)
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
	return map[string]string{"25": "réception", "465": "envoi", "587": "envoi", "993": "lecture (IMAP)"}[p.Port]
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
