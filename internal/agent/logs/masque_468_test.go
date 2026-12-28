// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import "testing"

// SPEC § 468 : un nom ou une date n'est pas un secret écrit dans les logs.
func TestRessembleSecretNoms(t *testing.T) {
	for v, voulu := range map[string]bool{
		"default/tls-cert-2024":                false,
		"tls-wildcard-2024":                    false,
		"2026-12-27T10:00:00Z":                 false,
		"file:/etc/ssl1/key.pem":               false,
		"a8f3k2l9x1":                           true,
		"550e8400-e29b-41d4-a716-446655440000": true,
		"eyJhbGciOi.J9abc123.def456":           true,
		"Zm9v/YmFyMTIz+w==":                    true,
		"hotte-20240101":                       true, // nombre long : dans le doute, signalé
	} {
		if ressembleSecret(v, false) != voulu {
			t.Errorf("%s : %v attendu", v, voulu)
		}
	}
	if !ressembleSecret("tls-wildcard-2024", true) {
		t.Error("forme sûre : toujours signalé")
	}
}
