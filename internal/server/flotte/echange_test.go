// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"net/http"
	"testing"

	"mirador-stack/internal/protocole"
)

// SPEC § 575 : échange annoncé au battement, écrit aussitôt ; un nom inconnu
// n'est jamais gardé (il serait montré dans l'interface).
func TestEchangeAuBattement(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	corps, _ := json.Marshal(protocole.Battement{Version: "1.2.3", Architecture: "amd64", Demarrage: t0})
	for _, x := range []struct {
		envoye, garde string
		pq            bool
	}{{"", "", false}, {"X25519MLKEM768", "X25519MLKEM768", true}, {"X25519", "X25519", false}, {"<script>", "", false}} {
		if w := b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "", protocole.EnteteEchange, x.envoye); w.Code != http.StatusNoContent {
			t.Fatal(x.envoye, w.Code)
		}
		ms, err := ListerMachines(ctx, b.db)
		if err != nil || len(ms) != 1 || ms[0].Echange != x.garde || ms[0].PostQuantique() != x.pq {
			t.Errorf("%q : %v %+v", x.envoye, err, ms)
		}
	}
}
