// SPDX-License-Identifier: GPL-3.0-or-later

package version

import "testing"

// Commit raccourci à 7 caractères (SPEC § 288) : l'image Docker donne les 40.
func TestComplete(t *testing.T) {
	v, c := Version, Commit
	defer func() { Version, Commit = v, c }()
	Version = "0.1.0"
	for commit, attendu := range map[string]string{
		"":        "0.1.0",
		"abc1234": "0.1.0 (abc1234)",
		"abc1234def5678abc1234def5678abc1234def56": "0.1.0 (abc1234)",
	} {
		if Commit = commit; Complete() != attendu {
			t.Errorf("commit %q : %q, attendu %q", commit, Complete(), attendu)
		}
	}
}
