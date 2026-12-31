// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/signature"
)

// cleDoubleDemo : passage à la nouvelle clé en cours (SPEC § 581), avec des clés
// faites pour l'occasion.
func cleDoubleDemo(ctx context.Context, t *testing.T, s *Serveur, now time.Time) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	k, err := signature.NouvellePrivee()
	if err != nil {
		t.Fatal(err)
	}
	cle, _ := k.Publique()
	a, err := signature.SignerAnnonce(priv, cle)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := json.Marshal(a)
	if err := flotte.DefinirClesPubliques(ctx, s.db, base64.StdEncoding.EncodeToString(pub), "demo", now); err != nil {
		t.Fatal(err)
	}
	if err := flotte.DefinirNouvelleCle(ctx, s.db, string(doc), "demo", now); err != nil {
		t.Fatal(err)
	}
	_, _ = s.db.Exec(`UPDATE machines SET battement_le = ? WHERE battement_le = 0 AND version_agent != '' AND nom != 'portable'`, now.Unix())
	_, _ = s.db.Exec(`UPDATE machines SET cle_double = CASE WHEN nom = 'nas-backup' THEN '' WHEN nom = 'vps-web' THEN 'manuelle'
		WHEN id % 2 = 0 THEN 'aucune' ELSE ? END`, majagent.EmpreinteCle(cle))
}
