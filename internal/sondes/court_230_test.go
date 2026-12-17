// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"errors"
	"testing"
)

// Revue du 16/12 (SPEC § 230.3) : la même panne donne la même raison,
// quel que soit le port local de l'essai.
func TestCourtSansPortLocal(t *testing.T) {
	a := court(errors.New("read tcp 192.0.2.3:42635->192.0.2.9:443: read: i/o problème"))
	b := court(errors.New("read tcp 192.0.2.3:51022->192.0.2.9:443: read: i/o problème"))
	if a != b {
		t.Fatalf("raisons différentes : %q / %q", a, b)
	}
}
