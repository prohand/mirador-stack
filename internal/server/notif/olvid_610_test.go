// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"testing"
	"time"
)

// TestVerificationOlvid : gRPC coupe une connexion vérifiée plus d'une fois
// toutes les 5 minutes, ou vérifiée sans appel en cours (« too_many_pings »,
// SPEC § 610). Timeout doit rester court : il sert à repérer un daemon disparu.
func TestVerificationOlvid(t *testing.T) {
	v := verificationOlvid
	if v.Time <= 5*time.Minute || v.PermitWithoutStream {
		t.Errorf("vérifications trop fréquentes pour le daemon Olvid : %+v", v)
	}
	if v.Timeout <= 0 || v.Timeout > delaiAppel {
		t.Errorf("daemon disparu repéré trop tard : %+v", v)
	}
}
