// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"time"
)

// Découverte des services du LAN (SPEC § 197) : le collecteur essaie une
// liste fixe de ports TCP courants (ssh, web, DNS…) sur les appareils
// qu'il voit déjà (table ARP), et envoie ceux qui répondent ; l'interface
// propose d'en faire des sondes. Coupée par défaut (Réglages › IPAM).

// Decouverte : réglage posé par le serveur, jamais saisi à la main. Seul
// le rythme est réglable : ni les ports ni les adresses (un serveur
// compromis ne fait pas scanner ce qu'il veut depuis le LAN).
type Decouverte struct {
	Intervalle Duree `json:"intervalle,omitempty"` // 6 h à 7 j (défaut 24 h)
}

// Bornes de la découverte.
const (
	IntervalleDecouverteDefaut = 24 * time.Hour
	// CapaciteDecouverte : le collecteur comprend la clé « decouverte » (un
	// plus ancien refuserait toute sa configuration : le serveur la lui
	// retire).
	CapaciteDecouverte = "decouverte"
)

// Valider : rythme dans les bornes.
func (d *Decouverte) Valider() error {
	if d.Intervalle != 0 && (time.Duration(d.Intervalle) < 6*time.Hour || time.Duration(d.Intervalle) > 7*24*time.Hour) {
		return errors.New("decouverte : intervalle de 6 h à 7 jours")
	}
	return nil
}
