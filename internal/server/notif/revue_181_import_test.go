// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"strings"
	"testing"

	"mirador-stack/internal/server/secrets"
)

// SPEC § 181 (revue du 10/12) : à l'import, un secret chiffré qui n'est pas
// le secret enregistré (ancien export) est refusé, même si l'adresse change
// en même temps ; l'adresse d'un heartbeat reste acceptée chiffrée.
func TestRevue181ChiffreInconnuRefuse(t *testing.T) {
	ancien, err := secrets.Chiffrer(cleTest, usageNtfy, "jeton-actuel")
	if err != nil {
		t.Fatal(err)
	}
	vieux, err := secrets.Chiffrer(cleTest, usageNtfy, "jeton-d-un-ancien-export")
	if err != nil {
		t.Fatal(err)
	}
	anciens := Canaux{Ntfy: &Ntfy{URL: "https://ntfy.example.org/sujet", Jeton: ancien}}

	// Même secret chiffré, même serveur : gardé.
	c, err := PreparerSecrets(Canaux{Ntfy: &Ntfy{URL: "https://ntfy.example.org/sujet", Jeton: ancien}}, anciens, cleTest)
	if err != nil || c.Ntfy.Jeton != ancien {
		t.Fatalf("secret actuel refusé : %v", err)
	}
	// Ancien chiffré vers une autre adresse : refusé.
	_, err = PreparerSecrets(Canaux{Ntfy: &Ntfy{URL: "https://piege.example.net/sujet", Jeton: vieux}}, anciens, cleTest)
	if err == nil || !strings.Contains(err.Error(), "jeton ntfy") {
		t.Fatalf("ancien chiffré vers une autre adresse accepté : %v", err)
	}
	// Ancien chiffré sans canal existant : refusé aussi.
	if _, err = PreparerSecrets(Canaux{Ntfy: &Ntfy{URL: "https://piege.example.net/sujet", Jeton: vieux}}, Canaux{}, cleTest); err == nil {
		t.Fatal("chiffré inconnu accepté sans canal existant")
	}
	// Heartbeat : l'adresse est le secret ; chiffrée par ce serveur, acceptée.
	hb, _ := secrets.Chiffrer(cleTest, usageHeartbeat, "https://hb.example.org/x")
	if _, err = PreparerSecrets(Canaux{Heartbeat: &Heartbeat{URL: hb}}, Canaux{}, cleTest); err != nil {
		t.Fatalf("heartbeat chiffré refusé : %v", err)
	}
}
