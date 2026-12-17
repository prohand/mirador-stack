// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/agent/majagent"
)

// Revue du 16/12 (SPEC § 230.3) : republier une version quand la base
// refuse l'écriture laisse l'ancien binaire en place (il correspond
// toujours à l'empreinte enregistrée) et aucun fichier temporaire.
func TestPublierBaseDAbord(t *testing.T) {
	b := nouveauBanc(t)
	ancienne := majagent.ClesPubliques
	majagent.ClesPubliques = ""
	defer func() { majagent.ClesPubliques = ancienne }()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err := DefinirClesPubliques(ctx, b.db, base64.StdEncoding.EncodeToString(pub), "admin", t0); err != nil {
		t.Fatal(err)
	}
	dossier := t.TempDir()
	v1 := []byte("agent v1")
	if err := Publier(ctx, b.db, dossier, signer(t, priv, "0.3.0", "amd64", v1), v1, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`CREATE TRIGGER refus BEFORE UPDATE ON versions_binaires BEGIN SELECT RAISE(ABORT, 'disque plein simulé'); END`); err != nil {
		t.Fatal(err)
	}
	v2 := []byte("agent v1 bis")
	if err := Publier(ctx, b.db, dossier, signer(t, priv, "0.3.0", "amd64", v2), v2, "admin", t0); err == nil {
		t.Fatal("écriture refusée attendue")
	}
	entrees, _ := os.ReadDir(dossier)
	for _, e := range entrees {
		if strings.Contains(e.Name(), ".tmp") {
			t.Errorf("temporaire laissé : %s", e.Name())
		}
		if got, _ := os.ReadFile(filepath.Join(dossier, e.Name())); !bytes.Equal(got, v1) {
			t.Errorf("%s remplacé alors que la base a refusé : %q", e.Name(), got)
		}
	}
}
