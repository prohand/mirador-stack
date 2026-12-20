// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package sondes

import (
	"context"
	"errors"
	"net"
)

// tracerIP : le chemin réseau n'est tracé que sous Linux (serveur et
// collecteur) ; l'agent Windows ou FreeBSD n'en fait jamais.
func tracerIP(context.Context, net.IP) ([]Saut, bool, error) {
	return nil, false, errors.New("trace possible sous Linux seulement")
}
