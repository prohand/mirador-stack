// SPDX-License-Identifier: GPL-3.0-or-later

package majserveur

import (
	"encoding/json"
	"strings"
	"testing"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/release"
	"mirador-stack/internal/signature"
)

// Nouvelle clé réglée (SPEC § 578) : le fichier de signatures est exigé.
func TestEmpreinteCleDouble(t *testing.T) {
	b := nouveauBanc(t)
	b.publier(t, "0.6.0")
	if e, err := b.h.empreinteSignee(t.Context(), "0.6.0"); err != nil || e != empreinteEssai {
		t.Fatalf("ancienne clé seule : %q %v", e, err)
	}
	k, _ := signature.NouvellePrivee()
	pub, _ := k.Publique()
	b.h.R.ClesPubliques = append(b.h.R.ClesPubliques, pub)
	if _, err := b.h.empreinteSignee(t.Context(), "0.6.0"); err == nil || !strings.Contains(err.Error(), "signatures introuvables") {
		t.Fatalf("sans signatures : %v", err)
	}
	const base = "https://github.com/prohand/mirador-stack/releases/download/v0.6.0/mirador-server-image-0.6.0"
	poser := func(k *signature.Privee) {
		var m protocole.Manifeste
		_ = json.Unmarshal(b.mfs[base+".manifeste.json"], &m)
		if err := release.SignerDouble(k, &m, nil); err != nil {
			t.Fatal(err)
		}
		b.mfs[base+".signatures.json"], _ = json.Marshal(m.Signatures)
	}
	poser(k)
	if e, err := b.h.empreinteSignee(t.Context(), "0.6.0"); err != nil || e != empreinteEssai {
		t.Fatalf("deux signatures : %q %v", e, err)
	}
	autre, _ := signature.NouvellePrivee()
	poser(autre)
	if _, err := b.h.empreinteSignee(t.Context(), "0.6.0"); err == nil {
		t.Error("autre clé acceptée")
	}
}
