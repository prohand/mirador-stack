// SPDX-License-Identifier: GPL-3.0-or-later

package bmc

import (
	"encoding/json"
	"strings"
	"testing"
)

// Carte qui répond une liste énorme d'éléments vides : bornée pendant le
// décodage (revue du 22/12, SPEC § 285).
func TestListeRedfishBornee(t *testing.T) {
	brut := `{"Members":[` + strings.Repeat("{},", 500_000) + `{}]}`
	var c struct {
		Members listeRedfish[lien] `json:"Members"`
	}
	if err := json.Unmarshal([]byte(brut), &c); err != nil || len(c.Members) != maxListeRedfish {
		t.Fatalf("%d éléments, %v", len(c.Members), err)
	}
	if err := json.Unmarshal([]byte(`{"Members":null}`), &c); err != nil || len(c.Members) != 0 {
		t.Fatalf("null : %d éléments, %v", len(c.Members), err)
	}
	if err := json.Unmarshal([]byte(`{"Members":[{"@odata.id":"/redfish/v1/a"}]}`), &c); err != nil || len(c.Members) != 1 || c.Members[0].ID != "/redfish/v1/a" {
		t.Fatalf("liste normale : %+v, %v", c.Members, err)
	}
}
