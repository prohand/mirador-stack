// SPDX-License-Identifier: GPL-3.0-or-later

// Package debit : seau à jetons, commun aux écoutes du collecteur (syslog,
// NetFlow). Revue du 16/12 (SPEC § 230.4) : il était écrit deux fois.
//
// Le seau se remplit de debit jetons par seconde, jusqu'à rafale ; chaque
// message en prend un. Seau vide : message refusé. Coût : 32 octets par
// seau, quelques opérations par message.
package debit

import "time"

// Seau : seau à jetons. Pas de verrou : à l'appelant d'en prendre un s'il
// est partagé entre goroutines.
type Seau struct {
	jetons        float64
	debit, rafale float64
	dernier       time.Time // dernier message vu (zéro : aucun)
}

// Nouveau : seau plein (une rafale permise dès le début).
func Nouveau(debit, rafale float64) Seau {
	return Seau{jetons: rafale, debit: debit, rafale: rafale}
}

// Prendre : un jeton à l'instant maintenant ; faux si le seau est vide.
func (b *Seau) Prendre(maintenant time.Time) bool {
	if !b.dernier.IsZero() {
		b.jetons = min(b.rafale, b.jetons+maintenant.Sub(b.dernier).Seconds()*b.debit)
	}
	b.dernier = maintenant
	if b.jetons < 1 {
		return false
	}
	b.jetons--
	return true
}

// Dernier : heure du dernier message vu (zéro : aucun).
func (b *Seau) Dernier() time.Time { return b.dernier }
