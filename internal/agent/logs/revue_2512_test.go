// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"testing"

	"mirador-stack/internal/protocole"
)

// Revue du 25/12, n° 19 : méthode avec « / » (clé puis code, PAM) et adresse
// IPv6 locale suivie de sa carte : connexions signalées.
func TestConnexionsSSHAvecPAM(t *testing.T) {
	tr := NewTraitement(Options{Debit: 1000, Rafale: 1000}, NewLot("h", "journal", "s", "e", 1<<20), nil)
	var vus []protocole.EvenementAgent
	tr.SignalerConnexions(func(e protocole.EvenementAgent) { vus = append(vus, e) })
	for _, l := range []string{
		"Accepted keyboard-interactive/pam for admin from 198.51.100.23 port 52344 ssh2",
		"Accepted gssapi-with-mic for bob from 198.51.100.24 port 52344 ssh2",
		"Accepted publickey for eve from fe80::1%eth0 port 52344 ssh2: ED25519 SHA256:abc",
	} {
		tr.Traiter(entree(l, 6, "ssh.service", "sshd", "syslog"))
	}
	attendus := [][2]string{{"198.51.100.23", "admin · keyboard-interactive/pam"}, {"198.51.100.24", "bob · gssapi-with-mic"}, {"fe80::1", "eve · publickey"}}
	if len(vus) != len(attendus) {
		t.Fatalf("connexions : %+v", vus)
	}
	for i, a := range attendus {
		if vus[i].Objet != a[0] || vus[i].Texte != a[1] {
			t.Errorf("connexion %d : %+v, attendu %v", i, vus[i], a)
		}
		if err := vus[i].Valider(); err != nil {
			t.Errorf("événement refusé par le serveur : %v", err)
		}
	}
}
