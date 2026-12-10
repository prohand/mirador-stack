// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"testing"

	"mirador-stack/internal/collecteur/syslog"
	"mirador-stack/internal/protocole"
)

// SPEC § 181 (revue du 10/12) : une ligne reçue n'a jamais l'ident des
// comptages du collecteur (sinon le serveur la compte comme N blocages),
// même si elle arrive dans la chaîne sans passer par Analyser.
func TestIdentReserveDansLaChaine(t *testing.T) {
	for _, app := range []string{protocole.IdentFlux, "Mirador-Flux", "mirador-x"} {
		champs := champsLigne(syslog.Ligne{Hote: "opnsense", App: app, Niveau: "info"})
		for _, c := range champs {
			if c[0] == "ident" && (c[1] == protocole.IdentFlux || c[1] != "x-"+app) {
				t.Errorf("ident %q → %q", app, c[1])
			}
		}
	}
	champs := champsLigne(syslog.Ligne{Hote: "opnsense", App: "sshd", Niveau: "info"})
	if champs[1][1] != "sshd" {
		t.Errorf("ident ordinaire changé : %v", champs)
	}
}
