// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package sondes

import (
	"encoding/binary"
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

// Erreur ICMP remise par le noyau, construite à la main (sock_extended_err
// puis l'adresse du routeur).
func TestDecoderErreur(t *testing.T) {
	d := make([]byte, 16+16)
	d[4], d[5] = unix.SO_EE_ORIGIN_ICMP, 11 // origine ICMP, « délai dépassé »
	binary.NativeEndian.PutUint16(d[16:], unix.AF_INET)
	copy(d[20:], []byte{192, 0, 2, 1})
	ip, typ, ok := decoderErreur(famille4, d)
	if !ok || typ != 11 || ip.String() != "192.0.2.1" {
		t.Errorf("IPv4 : %v %d %v", ip, typ, ok)
	}
	d6 := make([]byte, 16+28)
	d6[4], d6[5] = unix.SO_EE_ORIGIN_ICMP6, 3
	binary.NativeEndian.PutUint16(d6[16:], unix.AF_INET6)
	copy(d6[24:], net.ParseIP("2001:db8::fe"))
	ip, typ, ok = decoderErreur(famille6, d6)
	if !ok || typ != 3 || ip.String() != "2001:db8::fe" {
		t.Errorf("IPv6 : %v %d %v", ip, typ, ok)
	}
	d[4] = 1 // origine locale : ignorée
	if _, _, ok := decoderErreur(famille4, d); ok {
		t.Error("erreur locale acceptée")
	}
	if _, _, ok := decoderErreur(famille4, d[:10]); ok {
		t.Error("données courtes acceptées")
	}
	if seqEcho([]byte{8, 0, 0, 0, 0, 1, 0, 7}) != 7 || seqEcho(nil) != -1 {
		t.Error("numéro d'écho")
	}
}
