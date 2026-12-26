// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package dhcpvu

import (
	"context"
	"errors"
)

// Chercher : Linux seulement (le collecteur ne tourne que là).
func Chercher(context.Context) (*Fichier, error) { return nil, errors.ErrUnsupported }
