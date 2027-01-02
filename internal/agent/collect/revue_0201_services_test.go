// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"slices"
	"testing"
)

// Deux services sans lien dont le nom court est le même étaient réunis : un
// seul était surveillé. Les services par utilisateur restent réunis.
func TestNomsServices(t *testing.T) {
	const normal, modele, instance = 0x10, 0x60, 0xE0
	for _, c := range []struct {
		nom     string
		liste   []serviceWindows
		attendu []string
	}{
		{"deux SQL", []serviceWindows{{"MSSQL$SQL_2019", normal, 4}, {"MSSQL$SQL_2022", normal, 1}},
			[]string{"MSSQL$SQL_2019", "MSSQL$SQL_2022"}},
		{"seul : nom court d'avant", []serviceWindows{{"MSSQL$SQL_2019", normal, 4}, {"BITS", normal, 4}},
			[]string{"MSSQL$SQL", "BITS"}},
		{"nom court déjà pris", []serviceWindows{{"App", normal, 4}, {"App_2022", normal, 1}},
			[]string{"App", "App_2022"}},
		{"par utilisateur", []serviceWindows{{"CDPUserSvc", modele, 1}, {"CDPUserSvc_1a2b3", instance, 4}, {"CDPUserSvc_5f5f5", instance, 4}},
			[]string{"CDPUserSvc", "", ""}},
		{"par utilisateur, sans modèle", []serviceWindows{{"CDPUserSvc_1a2b3", instance, 4}, {"CDPUserSvc_5f5f5", instance, 4}},
			[]string{"CDPUserSvc", ""}},
		{"nom refusé", []serviceWindows{{"", normal, 4}, {"a b", normal, 4}}, []string{"", ""}},
	} {
		if r := nomsServices(c.liste); !slices.Equal(r, c.attendu) {
			t.Errorf("%s : %q, attendu %q", c.nom, r, c.attendu)
		}
	}
}
