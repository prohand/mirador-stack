// SPDX-License-Identifier: GPL-3.0-or-later

package leazone

import (
	"encoding/json"
	"strings"
	"testing"
)

// Revue du 16/12 (SPEC § 230.4) : au-delà de max, les éléments sont lus
// puis jetés sans être décodés (jsonborne) ; la suite de la réponse reste
// lue (liste nue et « items »).
func TestLireListeBornee(t *testing.T) {
	for _, corps := range []string{
		`[{"vlanId":1},{"vlanId":2},{"vlanId":3},{"vlanId":4}]`,
		`{"items":[{"vlanId":1},{"vlanId":2},{"vlanId":3},{"vlanId":4}],"total":4}`,
	} {
		var vus []int
		err := lireListe(json.NewDecoder(strings.NewReader(corps)), 2, func(v VLAN) { vus = append(vus, v.Numero) })
		if err != nil || len(vus) != 2 || vus[0] != 1 || vus[1] != 2 {
			t.Fatalf("%s : err=%v, vus=%v", corps, err, vus)
		}
	}
}
