// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

// Base des pays arrivée après le premier blocage : l'adresse restait sans pays.
func TestPaysConnuPlusTard(t *testing.T) {
	pays, n := "", 0
	m, err := Nouveau(context.Background(), Options{Maintenant: time.Now, Pays: func(netip.Addr) string { n++; return pays }})
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("45.0.0.1")
	if p := m.paysDe(ip); p != "" {
		t.Errorf("sans base : %q", p)
	}
	pays = "CN"
	if p := m.paysDe(ip); p != "CN" {
		t.Errorf("base arrivée, pays toujours %q", p)
	}
	if m.paysDe(ip); n != 2 {
		t.Errorf("%d recherches : un pays connu doit être gardé", n)
	}
}
