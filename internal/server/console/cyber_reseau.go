// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
)

// Bloquer un réseau depuis la carte des attaques (SPEC § 516) : seulement ses
// adresses déjà vues, jamais toute sa plage. Le réseau est choisi dans
// l'adresse de la page (« reseau ») ; les adresses sont montrées, cochées, et
// envoyées à « Liste de blocage », qui refait tous ses contrôles.

const (
	maxAdressesReseau = 100 // comme les adresses à confirmer
	maxNomReseau      = 200
	portsMontres      = 6
)

type blocageReseau struct {
	Nom        string
	IPs        []string
	Reste      int // pas montrées
	Deja       int // déjà dans la liste
	Protegees  int // jamais bloquées
	Boites     int // réseau d'un utilisateur : à voir une par une
	PasActive  bool
	Retour     string
	SansReseau string // la même page, panneau fermé
}

// Lien : la page avec ce réseau choisi.
func (v *carteAttaquesVue) lienReseau(nom string) string {
	f := v.F
	f.Reseau = nom
	return f.lien("#bloquer")
}

// Ici : retour après un clic sur « Bloquer » du tableau.
func (v *carteAttaquesVue) Ici() string {
	f := v.F
	f.Reseau = ""
	return f.lien("#adresses")
}

// retourAttaques : l'adresse de retour envoyée par le navigateur, réécrite avec
// les seuls choix connus : elle ne peut mener nulle part ailleurs.
func retourAttaques(texte string) (string, bool) {
	u, err := url.Parse(texte)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Path != "/cybersecurity" || u.Query().Get("vue") != "adresses" {
		return "", false
	}
	f := lireFiltreAttaques(u.Query())
	f.Reseau = ""
	switch u.Fragment {
	case "pays", "adresses":
		return f.lien("#" + u.Fragment), true
	}
	return f.lien(""), true
}

func (c *Console) blocageReseau(q *req, v *carteAttaquesVue, nom string, ips []string) *blocageReseau {
	ctx := q.r.Context()
	f := v.F
	f.Reseau = ""
	b := &blocageReseau{Nom: nom, SansReseau: f.lien("#pays"), Retour: f.lien("#pays")}
	r := c.lireBlocage(ctx)
	if !r.Actif {
		b.PasActive = true
		return b
	}
	l, err := c.listeBlocage(ctx, q.t)
	if err != nil {
		c.lectureRatee(ctx, "carte des attaques : liste de blocage", err)
		return nil
	}
	garde, err := c.jamaisBloquees(ctx, r, q.t)
	if err != nil {
		c.lectureRatee(ctx, "carte des attaques : adresses protégées", err)
		return nil
	}
	boites, err := c.reseauxUtilisateurs(ctx, ips)
	if err != nil {
		c.lectureRatee(ctx, "carte des attaques : utilisateurs de la messagerie", err)
		return nil
	}
	for _, ip := range ips {
		if l.bloque(ip) {
			b.Deja++
		} else if _, err := verifierAjout(q, garde, ip); err != nil {
			b.Protegees++
		} else if boites[ip] != "" {
			b.Boites++
		} else if len(b.IPs) < maxAdressesReseau {
			b.IPs = append(b.IPs, ip)
		} else {
			b.Reste++
		}
	}
	return b
}

// portVise : un port de la colonne « Ports les plus visés ».
type portVise struct {
	Port, Service, Lien string
	N, Pct              int
}

func (c *Console) portsVises(ctx context.Context, f filtreAttaques, debut, t time.Time) (out []portVise) {
	x := c.opt.Flux
	if x == nil || x.Entrants == nil {
		return nil
	}
	l, err := x.Entrants.PortsVises(ctx, debut, t, f.Pays, portsMontres)
	c.lectureRatee(ctx, "carte des attaques : ports", err)
	for _, p := range l {
		lien := url.Values{"port": {p.Nom}, "periode": {"24h"}}
		if f.Semaine {
			lien.Set("periode", "7j")
		}
		out = append(out, portVise{Port: p.Nom, Service: strings.ToUpper(nomsServices[p.Nom]), Lien: "/blocked-flows?" + lien.Encode(),
			N: int(p.N), Pct: pctDe(p.N, max(l[0].N, 1))})
	}
	return out
}

// --- Grand écran -------------------------------------------------------------------

// rondDirect : un rond, dessiné par attaques-direct.js.
type rondDirect struct {
	Code   string  `json:"c"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	R      float64 `json:"r"`
	Police float64 `json:"f,omitempty"`
	Texte  string  `json:"t,omitempty"`
}

// fondCarte : ce que le grand écran montre depuis hier. Le total de l'Europe
// n'y est pas : vos serveurs et leur pare-feu sont dessinés à cet endroit.
type fondCarte struct {
	Pays   map[string]string `json:"p"` // code → classe
	Monde  []rondDirect      `json:"m"`
	Europe []rondDirect      `json:"e"`
}

func fondDe(b bilanAttaques, maison [2]float64) *fondCarte {
	f := &fondCarte{Pays: map[string]string{}, Monde: []rondDirect{}, Europe: []rondDirect{}}
	passes := b.parPays("")
	for code := range b.Arrets {
		if code != "" {
			f.Pays[code] = "arret"
		}
	}
	for code := range passes {
		if code != "" {
			f.Pays[code] = "passe"
		}
	}
	monde, europe := rondsAttaques(i18n.FR, passes, maison, func(string, int, *rondCarte) {})
	rendre := func(l []rondCarte) (out []rondDirect) {
		out = []rondDirect{}
		for _, r := range l {
			if r.Code == "" {
				continue
			}
			x := rondDirect{Code: r.Code, X: arrondi1(r.X), Y: arrondi1(r.Y), R: arrondi1(r.R), Police: arrondi1(r.Police)}
			if x.Police > 0 {
				x.Texte = r.Texte
			}
			out = append(out, x)
		}
		return out
	}
	f.Monde, f.Europe = rendre(monde), rendre(europe)
	return f
}
