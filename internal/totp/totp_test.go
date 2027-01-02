// SPDX-License-Identifier: GPL-3.0-or-later

package totp

import (
	"strings"
	"testing"
	"time"
)

// Vecteurs de la RFC 6238 (SHA-1), et clé écrite comme les applications la montrent.
func TestCode(t *testing.T) {
	cle := Base32.EncodeToString([]byte("12345678901234567890"))
	for s, attendu := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if c, err := A(cle, time.Unix(s, 0)); err != nil || c != attendu {
			t.Errorf("%d : %s (%v), attendu %s", s, c, err, attendu)
		}
	}
	ecrite := strings.ToLower(cle[:4] + " " + cle[4:8] + "-" + cle[8:] + "==")
	if c, err := A(ecrite, time.Unix(59, 0)); err != nil || c != "287082" {
		t.Errorf("clé avec espaces : %s (%v)", c, err)
	}
	if Verifier(ecrite) != nil || Verifier("1890") == nil || Verifier("ABCD") == nil || Verifier("") == nil {
		t.Error("vérification de la clé")
	}
}
