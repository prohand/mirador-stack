// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Alertes d'une adresse déjà bloquée (SPEC § 609). « Attaques web » et
// « Connexions Windows ratées » comptent l'heure écoulée : sans ce qui suit,
// elles restaient affichées une heure après le blocage.

// BlocageAdresse : blocage en cours d'une adresse.
type BlocageAdresse struct {
	Depuis time.Time
	// Crowdsec : bannie par CrowdSec. Un proxy branché dessus répond 403 et
	// l'écrit dans son journal : ces requêtes-là sont bien arrêtées.
	Crowdsec bool
}

// suivreAuto (sous verrou) : depuis quand chaque adresse publiée sans
// confirmation est dans la liste. Une confirmation finie ne compte plus.
// Rien de gardé sur le disque : après un redémarrage, celles déjà là ont un
// début inconnu.
func (k *cacheBlocage) suivreAuto(r ReglageBlocage, l listeCalculee, t time.Time) {
	debut := t.Unix()
	if k.auto == nil {
		debut = 0
	}
	ajouts := make(map[string]bool, len(r.Ajouts))
	for _, a := range r.Ajouts {
		if a.Jusqu > t.Unix() {
			ajouts[a.IP] = true
		}
	}
	auto := map[string]int64{}
	for _, ip := range l.Publiees {
		if ajouts[ip] {
			continue
		}
		if d, deja := k.auto[ip]; deja {
			auto[ip] = d
		} else {
			auto[ip] = debut
		}
	}
	k.auto = auto
}

// Blocages : de quoi savoir, pour une adresse, si elle est bloquée et depuis
// quand : liste de blocage (adresse ou réseau publiés) et CrowdSec. La liste
// n'est lue qu'une fois, à la première adresse demandée. Début inconnu : rien,
// l'alerte garde son comportement normal.
func (c *Console) Blocages(ctx context.Context, t time.Time) func(ip string) (BlocageAdresse, bool) {
	var lue bool
	var r ReglageBlocage
	var l listeCalculee
	var auto map[string]int64
	lire := func() {
		lue = true
		x, err := c.lireBlocageSur(ctx)
		if err != nil || !x.Actif {
			return
		}
		liste, err := c.listeBlocage(ctx, t)
		if err != nil {
			return // déjà dans le journal
		}
		c.blocage.mu.Lock()
		auto = c.blocage.auto // remplacée, jamais modifiée
		c.blocage.mu.Unlock()
		r, l = x, liste
	}
	return func(ip string) (BlocageAdresse, bool) {
		a, err := netip.ParseAddr(ip)
		if err != nil { // « - », adresse masquée
			return BlocageAdresse{}, false
		}
		a = a.Unmap().WithZone("")
		if !lue {
			lire()
		}
		var b BlocageAdresse
		noter := func(depuis int64) { // plusieurs blocages : le plus ancien
			if x := time.Unix(depuis, 0); depuis > 0 && (b.Depuis.IsZero() || x.Before(b.Depuis)) {
				b.Depuis = x
			}
		}
		if slices.Contains(l.Publiees, a.String()) {
			noter(auto[a.String()])
			for _, x := range r.Ajouts {
				if x.IP == a.String() && x.Jusqu > t.Unix() {
					noter(x.Depuis)
				}
			}
		}
		for _, p := range l.Plages {
			if !p.Contains(a) {
				continue
			}
			for _, x := range r.Plages {
				if x.IP == p.String() && x.Jusqu > t.Unix() {
					noter(x.Depuis)
				}
			}
		}
		if c.crowdsecActif() {
			if d := c.opt.Crowdsec.BannieDepuis(a, t); d > 0 {
				b.Crowdsec = true
				noter(d)
			}
		}
		return b, !b.Depuis.IsZero()
	}
}

// fermerBloquees : juste après un blocage fait ici, ferme les alertes de ces
// adresses sans attendre le prochain contrôle. Les autres blocages (CrowdSec
// tout seul) sont vus par le contrôle, en deux minutes au plus.
func (c *Console) fermerBloquees(ctx context.Context, t time.Time) {
	if c.opt.Alertes == nil {
		return
	}
	bloquee := c.Blocages(ctx, t)
	var ids []int64
	for _, a := range c.opt.Alertes.EnCours() {
		if a.Etat != alertes.Active || a.Regle != "AttaquesWeb" && a.Regle != "WindowsConnexionsRatees" {
			continue
		}
		if _, oui := bloquee(a.Etiquettes.Get("adresse")); oui {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) > 0 {
		c.opt.Alertes.Fermer(ctx, ids...)
	}
}
