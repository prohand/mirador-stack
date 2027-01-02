// SPDX-License-Identifier: GPL-3.0-or-later

// Package busdbus : connexion au bus système (D-Bus) avec un délai.
//
// dbus.ConnectSystemBus attend sans fin si le bus accepte la connexion sans
// répondre (bus bloqué) : l'agent n'envoyait plus aucune mesure et ne
// s'arrêtait plus (SPEC § 625).
package busdbus

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

// Delai : temps laissé au bus pour accepter la connexion.
const Delai = 2 * time.Second

// Connecter ouvre une connexion au bus système. Le délai ne vaut que pour la
// connexion : ensuite, chaque appel a le sien.
func Connecter() (*dbus.Conn, error) { return connecter(Delai) }

func connecter(delai time.Duration) (*dbus.Conn, error) {
	ctx, annuler := context.WithCancel(context.Background())
	minuterie := time.AfterFunc(delai, annuler)
	c, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if !minuterie.Stop() && err == nil { // délai fini au même instant : connexion déjà coupée
		_ = c.Close()
		c, err = nil, context.DeadlineExceeded
	}
	if err != nil {
		annuler()
		return nil, err
	}
	// Le contexte vit autant que la connexion : Close la libère.
	return c, nil
}
