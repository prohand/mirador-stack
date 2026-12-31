// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
)

// SPEC § 581 : le battement dit quelle nouvelle clé la machine a, ou pourquoi
// elle n'en a pas.
func TestBattementCleDouble(t *testing.T) {
	var recu string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recu = r.Header.Get(protocole.EnteteCleDouble)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	pub, priv, _ := ed25519.GenerateKey(nil)
	_, autre, _ := ed25519.GenerateKey(nil)
	// Clé intégrée : un fichier de clés n'est lu que s'il appartient à root, et
	// ce test tourne aussi sans root.
	ancienne := majagent.ClesPubliques
	defer func() { majagent.ClesPubliques = ancienne }()
	majagent.ClesPubliques = base64.StdEncoding.EncodeToString(pub)
	k, _ := signature.NouvellePrivee()
	cle, _ := k.Publique()
	for _, x := range []struct {
		nom           string
		auto, sansMaj bool
		signataire    ed25519.PrivateKey // document gardé par l'agent
		voulu         string
	}{
		{"pas encore", true, false, nil, protocole.CleDoubleAucune},
		{"mises à jour coupées", false, false, nil, protocole.CleDoubleManuelle},
		{"sans installateur", true, true, nil, protocole.CleDoubleManuelle},
		{"adoptée", true, false, priv, majagent.EmpreinteCle(cle)},
		{"adoptée, mises à jour coupées depuis", false, false, priv, majagent.EmpreinteCle(cle)},
		{"document d'une autre clé", true, false, autre, protocole.CleDoubleAucune},
	} {
		dir := t.TempDir()
		l := &Lien{Cfg: config.Agent{Serveur: srv.URL, MajAuto: x.auto}, Token: "t", Client: srv.Client(),
			Journal: slog.New(slog.NewTextHandler(io.Discard, nil)), confirme: make(chan struct{})}
		if !x.sansMaj {
			l.Installateur = majagent.NewInstallateur(dir, "")
		}
		if err := l.battre(t.Context()); err != nil {
			t.Fatal(x.nom, err)
		}
		if x.signataire != nil {
			// Adoptée en cours de route : relue après l'adoption, pas avant.
			a, _ := signature.SignerAnnonce(x.signataire, cle)
			if err := majagent.GarderAnnonce(dir, a); err != nil {
				t.Fatal(err)
			}
			l.cleDouble = ""
			if err := l.battre(t.Context()); err != nil {
				t.Fatal(x.nom, err)
			}
		}
		if recu != x.voulu {
			t.Errorf("%s : %q, voulu %q", x.nom, recu, x.voulu)
		}
	}
}
