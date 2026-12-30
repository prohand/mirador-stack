// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"net/netip"
	"slices"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/flotte"
)

// Ce qui change sur la carte des attaques, et ce qui est visé (SPEC § 515).
//
// On compare hier à avant-hier : deux jours entiers (UTC). Aujourd'hui n'est
// pas fini, et les connexions SSH ratées sont comptées par jour.

// vuesLues : lignes lues par source ; au-delà, rien n'est comparé plutôt que
// comparé de travers.
const vuesLues = 50000

// passage : une adresse vue par une source, un jour donné.
type passage struct {
	Jour    int64
	IP      string
	Genre   string // attaques.SSH…
	Cible   string // machine ou serveur visé
	N       int
	PareFeu bool // CrowdSec : refus du pare-feu ou décision à la main
}

// chaquePassage : tout ce qui a atteint un service depuis debut (jours
// entiers). complet : aucune source n'a dépassé vuesLues ni échoué.
func (c *Console) chaquePassage(ctx context.Context, debut, t time.Time, f func(passage)) (complet bool) {
	complet = true
	lire := func(quoi string, lecture func(vu func(passage)) error) {
		n := 0
		err := lecture(func(p passage) {
			if n++; n > vuesLues {
				return
			}
			if a, err := netip.ParseAddr(p.IP); err == nil && !flotte.AdresseLocale(a) {
				f(p)
			}
		})
		c.lectureRatee(ctx, "carte des attaques : "+quoi, err)
		complet = complet && err == nil && n <= vuesLues
	}
	if x := c.opt.Flux; x != nil && x.SSH != nil {
		lire("SSH", func(vu func(passage)) error {
			return x.SSH.ChaqueVue(ctx, debut, vuesLues+1, func(jour int64, ip, machine string) {
				vu(passage{Jour: jour, IP: ip, Genre: attaques.SSH, Cible: machine, N: 1})
			})
		})
	}
	if c.opt.Messagerie != nil {
		for _, s := range c.opt.Messagerie.Liste() {
			nom := premierTexte(s.Etat().Nom, s.ID)
			lire("messagerie", func(vu func(passage)) error {
				return s.ChaqueRefus(ctx, debut, vuesLues+1, func(jour int64, ip string, n int) {
					vu(passage{Jour: jour, IP: ip, Genre: attaques.Messagerie, Cible: nom, N: n})
				})
			})
		}
	}
	if c.crowdsecActif() {
		lire("CrowdSec", func(vu func(passage)) error {
			return c.opt.Crowdsec.ChaqueVue(ctx, debut.Unix(), vuesLues+1, func(jour int64, ip, scenario, machine string) {
				vu(passage{Jour: jour, IP: ip, Genre: attaques.CrowdSec, Cible: machine, N: 1, PareFeu: crowdsec.DuPareFeu(scenario) || crowdsec.ALaMain(scenario)})
			})
		})
	}
	c.ecrireEchecs(ctx, t)
	lire("mirador", func(vu func(passage)) error {
		return c.parcourirLignes(ctx, `SELECT jour, ip, n FROM console_echecs WHERE jour >= ? ORDER BY jour DESC LIMIT ?`, []any{debut.Unix(), vuesLues + 1}, func(lire func(...any) error) error {
			p := passage{Genre: attaques.Mirador, Cible: "Mirador"}
			err := lire(&p.Jour, &p.IP, &p.N)
			vu(p)
			return err
		})
	})
	lire("attaques web", func(vu func(passage)) error {
		return c.parcourirLignes(ctx, `SELECT DISTINCT seau / 86400 * 86400, adresse, machine FROM cyber_evenements
			WHERE type = '`+cyber.WebAttaque+`' AND seau >= ? AND adresse != '' ORDER BY 1 DESC LIMIT ?`, []any{debut.Unix(), vuesLues + 1}, func(lire func(...any) error) error {
			p := passage{Genre: attaques.Web, N: 1}
			err := lire(&p.Jour, &p.IP, &p.Cible)
			vu(p)
			return err
		})
	})
	return complet
}

// noter : ajoute un passage à ce qu'on sait de l'adresse.
func (a *adresseCyber) noter(p passage) {
	switch p.Genre {
	case attaques.SSH:
		a.SSH += p.N
	case attaques.Messagerie:
		a.Mail += p.N
	case attaques.CrowdSec:
		a.CS += p.N
		a.CSPasse = a.CSPasse || !p.PareFeu
	case attaques.Mirador:
		a.Mirador += p.N
	case attaques.Web:
		a.Web += p.N
	}
}

// ecartPays : adresses qui ont passé le pare-feu, hier et avant-hier.
type ecartPays struct {
	Hier, Avant int
	Nouveau     bool // vu depuis hier, pas dans les jours d'avant
}

// evolutionAttaques : nil si on ne peut pas comparer (mirador trop récent,
// lecture incomplète).
type evolutionAttaques struct {
	Total ecartPays
	Pays  map[string]ecartPays
}

// joursCompares : aujourd'hui, hier, avant-hier et les quatre jours d'avant
// (les adresses sont gardées 7 jours).
const joursCompares = 7

// adresseJour : une adresse, un jour ; jour : 0 aujourd'hui, 1 hier…
type adresseJour struct {
	ip   string
	jour int8
}

// passagesParJour : aujourd'hui et les jours d'avant, joursCompares au plus.
func (c *Console) passagesParJour(ctx context.Context, jours int, t time.Time) (par map[adresseJour]*adresseCyber, complet bool) {
	auj := debutJour(t)
	par = map[adresseJour]*adresseCyber{}
	complet = c.chaquePassage(ctx, time.Unix(auj-int64(jours-1)*86400, 0), t, func(p passage) {
		n := (auj - p.Jour) / 86400
		if n < 0 || n >= int64(jours) {
			return
		}
		k := adresseJour{p.IP, int8(n)} // #nosec G115 -- 0 à 6
		if par[k] == nil {
			par[k] = &adresseCyber{}
		}
		par[k].noter(p)
	})
	return par, complet
}

func (c *Console) evolutionAttaques(ctx context.Context, genre string, t time.Time) *evolutionAttaques {
	par, complet := c.passagesParJour(ctx, joursCompares, t)
	if !complet {
		return nil
	}
	e := &evolutionAttaques{Pays: map[string]ecartPays{}}
	ancien, avant := false, map[string]bool{}
	for k, a := range par {
		ancien = ancien || k.jour >= 3
		if !a.Passe() || !a.touche(genre) {
			continue
		}
		pays := paysDeTexte(c, k.ip)
		x := e.Pays[pays]
		switch k.jour {
		case 0:
			x.Nouveau = true
		case 1:
			x.Hier, x.Nouveau = x.Hier+1, true
			e.Total.Hier++
		case 2:
			x.Avant++
			e.Total.Avant++
		}
		if k.jour >= 2 {
			avant[pays] = true
		}
		e.Pays[pays] = x
	}
	if !ancien { // rien d'avant avant-hier : mirador vient peut-être d'arriver
		return nil
	}
	for pays := range avant {
		x := e.Pays[pays]
		x.Nouveau = false
		e.Pays[pays] = x
	}
	return e
}

// Hausse : assez de plus pour être signalé à côté du pays.
func (e ecartPays) Hausse() int {
	if d := e.Hier - e.Avant; d >= 3 && d*5 >= e.Avant {
		return d
	}
	return 0
}

// texteEcart : « Hier : 5 de plus qu'avant-hier ».
func texteEcart(l i18n.Langue, e ecartPays) string {
	d := e.Hier - e.Avant
	switch {
	case d > 0:
		return i18n.Tf(l, "Hier : %d de plus qu'avant-hier", d)
	case d < 0:
		return i18n.Tf(l, "Hier : %d de moins qu'avant-hier", -d)
	}
	return i18n.T(l, "Hier : autant qu'avant-hier")
}

// compteNom : une ligne du détail d'un pays.
type compteNom struct {
	Nom  string
	N    int
	Lien string // « Bloquer » (réseaux seulement)
}

// lignesDetail : trois lignes par colonne, quatre s'il n'en reste qu'une ; le
// reste est compté.
const lignesDetail = 3

// premiersNoms : les plus fréquents, et combien d'autres noms.
func premiersNoms(par map[string]int) (l []compteNom, reste int) {
	for nom, n := range par {
		l = append(l, compteNom{Nom: nom, N: n})
	}
	slices.SortFunc(l, func(a, b compteNom) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Nom, b.Nom)) })
	if len(l) > lignesDetail+1 {
		return l[:lignesDetail], len(l) - lignesDetail
	}
	return l, 0
}

// detailPays : le pays choisi, sous la carte.
type detailPays struct {
	Passees, Arretees int
	Ecart             string
	Reseaux, Cibles   []compteNom
	ResteR, ResteC    int
	Bloquer           *blocageReseau // réseau choisi
	Lues              int            // réseaux cherchés pour ces adresses seulement ; 0 : toutes
}

// maxReseauxPays : adresses dont on cherche le réseau ; la base est un fichier
// lu d'un bout à l'autre, et 2 000 réponses sont gardées en mémoire.
const maxReseauxPays = 500

// detailler : réseaux et cibles des adresses ips (les plus insistantes
// d'abord), toutes du pays choisi.
func (c *Console) detailler(q *req, v *carteAttaquesVue, d *detailPays, reseau string, ips []string) {
	ctx, debut, t := q.r.Context(), debutAttaques(v.F.Semaine, q.t), q.t
	choisies := make(map[string]bool, len(ips))
	for _, ip := range ips {
		choisies[ip] = true
	}
	cibles := map[string]map[string]bool{}
	viser := func(cible, ip string) {
		if cible == "" || !choisies[ip] {
			return
		}
		if cibles[cible] == nil {
			cibles[cible] = map[string]bool{}
		}
		cibles[cible][ip] = true
	}
	if v.F.Arretees {
		if f := c.opt.Flux; f != nil && f.Entrants != nil {
			c.lectureRatee(ctx, "carte des attaques : pare-feu", f.Entrants.ChaquePareFeu(ctx, debut, t, func(ip, pf string) { viser(pf, ip) }))
		}
	} else {
		c.chaquePassage(ctx, debut, t, func(p passage) {
			if !p.PareFeu && (v.F.Genre == "" || v.F.Genre == p.Genre) {
				viser(p.Cible, p.IP)
			}
		})
	}
	n := map[string]int{}
	for cible, x := range cibles {
		n[cible] = len(x)
	}
	d.Cibles, d.ResteC = premiersNoms(n)
	if len(ips) > maxReseauxPays {
		ips, d.Lues = ips[:maxReseauxPays], maxReseauxPays
	}
	n = map[string]int{}
	var duReseau []string // dans l'ordre : les plus insistantes d'abord
	noms := c.reseauxDe(ips)
	for _, ip := range ips {
		if nom := noms[ip].Nom; nom != "" {
			n[nom]++
			if nom == reseau {
				duReseau = append(duReseau, ip)
			}
		}
	}
	d.Reseaux, d.ResteR = premiersNoms(n)
	for i := range d.Reseaux {
		d.Reseaux[i].Lien = v.lienReseau(d.Reseaux[i].Nom)
	}
	if len(duReseau) > 0 {
		d.Bloquer = c.blocageReseau(q, v, reseau, duReseau)
	}
}
