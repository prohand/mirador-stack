// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"crypto/tls"
	"testing"
)

func TestEchange(t *testing.T) {
	for c, pq := range map[tls.CurveID]bool{tls.X25519: false, tls.CurveP256: false, tls.X25519MLKEM768: true, tls.SecP256r1MLKEM768: true, tls.SecP384r1MLKEM1024: true} {
		nom := NomEchange(&tls.ConnectionState{CurveID: c})
		if lu, ok := LireEchange(nom); !ok || lu != c || PostQuantique(c) != pq {
			t.Errorf("%s : %v %v", nom, lu, ok)
		}
	}
	if n := NomEchange(nil) + NomEchange(&tls.ConnectionState{}) + NomEchange(&tls.ConnectionState{CurveID: 1234}); n != "" {
		t.Errorf("nom inattendu : %q", n)
	}
	for _, n := range []string{"", "<b>", "CurveID(1234)", "x25519"} {
		if _, ok := LireEchange(n); ok {
			t.Errorf("%q accepté", n)
		}
	}
}
