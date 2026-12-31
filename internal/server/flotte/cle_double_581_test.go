// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/protocole"
)

// SPEC § 581 : clé annoncée au battement, écrite aussitôt ; un texte inconnu
// n'est jamais gardé (il serait montré dans l'interface).
func TestCleDoubleAuBattement(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	corps, _ := json.Marshal(protocole.Battement{Version: "1.2.3", Architecture: "amd64", Demarrage: t0})
	e := strings.Repeat("0a", 8)
	for _, x := range [][2]string{{"", ""}, {e, e}, {"aucune", "aucune"}, {"manuelle", "manuelle"}, {e + "," + e, e + "," + e},
		{"<script>", ""}, {strings.ToUpper(e), ""}, {strings.Repeat(e+",", 9) + e, ""}, {e, e}, {"", ""}} {
		if w := b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "", protocole.EnteteCleDouble, x[0]); w.Code != http.StatusNoContent {
			t.Fatal(x[0], w.Code)
		}
		ms, err := ListerMachines(ctx, b.db)
		if err != nil || len(ms) != 1 || ms[0].CleDouble != x[1] {
			t.Errorf("%q : %v %+v", x[0], err, ms)
		}
	}
}
