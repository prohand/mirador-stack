// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package dhcpvu

import (
	"net"
	"net/netip"
	"testing"
	"time"
)

// Vrai échange sur la boucle locale, avec des ports libres : une demande
// perdue, puis deux serveurs qui répondent, dont un deux fois.
func TestChercher(t *testing.T) {
	srv, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	defer srv.Close()
	libre, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Skip(err)
	}
	port := libre.LocalAddr().(*net.UDPAddr).Port
	_ = libre.Close()
	go func() {
		b := make([]byte, 1500)
		for i := 0; ; i++ {
			n, de, err := srv.ReadFromUDP(b)
			if err != nil {
				return
			}
			if i == 0 {
				continue // perdue
			}
			for _, x := range []byte{1, 1, 66} {
				_, _ = srv.WriteToUDP(reponse(b[:n], 53, 1, 2, 54, 4, 192, 0, 2, x), de)
			}
		}
	}()
	c := chercheur{client: port, serveur: srv.LocalAddr().(*net.UDPAddr).Port, vers: netip.MustParseAddr("127.0.0.1"),
		delai: time.Second, relance: 100 * time.Millisecond}
	f := c.chercher(t.Context(), []net.Interface{{Name: "lo", HardwareAddr: macTest}, {Name: "absente9", HardwareAddr: macTest}})
	if len(f.Echecs) == 2 {
		t.Skipf("liaison à une interface refusée ici : %+v", f.Echecs)
	}
	if len(f.Serveurs) != 2 || f.Serveurs[0].Serveur != "192.0.2.1" || f.Serveurs[1].Serveur != "192.0.2.66" || f.Serveurs[0].Interface != "lo" {
		t.Errorf("%+v", f)
	}
	if len(f.Echecs) != 1 || f.Echecs[0].Interface != "absente9" {
		t.Errorf("échecs : %+v", f.Echecs)
	}
}
