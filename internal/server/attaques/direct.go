// SPDX-License-Identifier: GPL-3.0-or-later

// Package attaques : essais venus d'Internet que le pare-feu a laissés passer,
// pour le grand écran « Attaques en direct » (SPEC § 510).
//
// Tout reste en mémoire : les derniers essais (le fil et les traits de la
// carte) et un compteur par minute sur une heure. Rien n'est écrit sur le
// disque ; au redémarrage du serveur, les compteurs repartent de zéro. Les
// blocages des pare-feu ont déjà leur propre mémoire (paquet fluxbloques).
package attaques

import (
	"net/netip"
	"sync"
	"time"

	"mirador-stack/internal/server/flotte"
)

// Genres : ce qui a reçu l'essai.
const (
	Messagerie = "mail"
	SSH        = "ssh"
	Web        = "web"
	CrowdSec   = "cs"
	Mirador    = "mirador"
)

// Genres dans l'ordre d'affichage.
var Genres = []string{Messagerie, SSH, Web, CrowdSec, Mirador}

const (
	maxRecents = 200
	maxTexte   = 80 // octets gardés du lieu et du détail
	duree      = time.Hour
)

// Evenement : un essai (ou N identiques).
type Evenement struct {
	ID     int64 // donné par Noter
	Le     time.Time
	Genre  string
	IP     string
	Lieu   string // machine ou serveur visé
	Detail string // service de messagerie, genre d'attaque web, scénario de CrowdSec
	Banni  bool   // CrowdSec : une décision a été prise
	Cle    int64  // numéro de l'alerte de CrowdSec ; 0 : aucun
	N      int
}

type caseMinute struct {
	debut int64 // minute (s)
	n     int
}

// Direct : un pointeur nil ne garde rien.
type Direct struct {
	Maintenant func() time.Time

	mu      sync.Mutex
	depuis  time.Time
	recents []Evenement // du plus ancien au plus récent
	dernier int64
	signal  chan struct{}
	minutes map[string]*[60]caseMinute
}

// Nouveau : maintenant peut être nil.
func Nouveau(maintenant func() time.Time) *Direct {
	if maintenant == nil {
		maintenant = time.Now
	}
	d := &Direct{Maintenant: maintenant, depuis: maintenant(), signal: make(chan struct{}), minutes: map[string]*[60]caseMinute{}}
	for _, g := range Genres {
		d.minutes[g] = &[60]caseMinute{}
	}
	return d
}

// Noter : garde l'essai. Laissés de côté : une adresse locale (quelqu'un de la
// maison qui se trompe), un essai de plus d'une heure (historique relu, agent
// qui rattrape son retard), une alerte de CrowdSec déjà vue.
func (d *Direct) Noter(e Evenement) {
	if d == nil || d.minutes[e.Genre] == nil {
		return
	}
	a, err := netip.ParseAddr(e.IP)
	if err != nil || flotte.AdresseLocale(a) {
		return
	}
	e.IP, e.N = a.Unmap().WithZone("").String(), max(e.N, 1)
	e.Lieu, e.Detail = borner(e.Lieu), borner(e.Detail)
	t := d.Maintenant()
	if e.Le.After(t) {
		e.Le = t
	}
	// 59 min avant la minute en cours : une de plus tomberait sur sa case.
	if e.Le.Before(t.Truncate(time.Minute).Add(time.Minute - duree)) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if e.Cle != 0 {
		for i := range d.recents {
			if d.recents[i].Genre == e.Genre && d.recents[i].Cle == e.Cle {
				return
			}
		}
	}
	min := e.Le.Unix() / 60 * 60
	if c := &d.minutes[e.Genre][(min/60)%60]; c.debut == min {
		c.n += e.N
	} else {
		*c = caseMinute{min, e.N}
	}
	d.dernier++
	e.ID = d.dernier
	if len(d.recents) >= maxRecents {
		copy(d.recents, d.recents[1:])
		d.recents = d.recents[:maxRecents-1]
	}
	d.recents = append(d.recents, e)
	close(d.signal)
	d.signal = make(chan struct{})
}

func borner(s string) string {
	if len(s) <= maxTexte {
		return s
	}
	r := []rune(s[:maxTexte])
	return string(r[:len(r)-1]) + "…"
}

// Depuis : essais arrivés après le numéro apres (les n plus récents), et un
// canal fermé à la prochaine arrivée (nil, donc jamais, sans suivi).
func (d *Direct) Depuis(apres int64, n int) ([]Evenement, <-chan struct{}) {
	if d == nil {
		return nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	i := len(d.recents)
	for i > 0 && d.recents[i-1].ID > apres && len(d.recents)-i < n {
		i--
	}
	return append([]Evenement(nil), d.recents[i:]...), d.signal
}

// ParMinute : essais de ce genre pour chacune des 60 dernières minutes, celle
// en cours comprise (la dernière).
func (d *Direct) ParMinute(genre string) (out [60]int) {
	if d == nil || d.minutes[genre] == nil {
		return out
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	fin := d.Maintenant().Unix() / 60 * 60
	for i := range out {
		min := fin - int64(59-i)*60
		if c := d.minutes[genre][(min/60)%60]; c.debut == min {
			out[i] = c.n
		}
	}
	return out
}

// Debut : début du suivi (démarrage du serveur).
func (d *Direct) Debut() time.Time {
	if d == nil {
		return time.Time{}
	}
	return d.depuis
}
