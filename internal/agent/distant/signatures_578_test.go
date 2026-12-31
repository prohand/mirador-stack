// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
	"mirador-stack/internal/version"
)

// L'agent demande les nouvelles signatures (SPEC § 578) et s'en sert avant de
// télécharger : sans elles, une machine qui a la nouvelle clé ne télécharge rien.
func TestNouvellesSignaturesAgent(t *testing.T) {
	k, err := signature.NouvellePrivee()
	if err != nil {
		t.Fatal(err)
	}
	ancienne, ancienneVersion := majagent.ClesPubliques, version.Version
	defer func() { majagent.ClesPubliques, version.Version = ancienne, ancienneVersion }()
	version.Version = "1.0.0"
	if majagent.ClesPubliques, err = k.Publique(); err != nil {
		t.Fatal(err)
	}
	m := &protocole.Manifeste{Version: "99.0.0", Architecture: runtime.GOARCH, SHA256: strings.Repeat("a", 64), Taille: 10}
	rep := protocole.ReponseMaj{Manifeste: m}
	telecharge, demande := false, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != protocole.CheminMaj {
			telecharge = true
			http.NotFound(w, r)
			return
		}
		demande = r.Header.Get(protocole.EnteteSignatures)
		_ = json.NewEncoder(w).Encode(rep)
	}))
	defer srv.Close()
	dossier := t.TempDir()
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Installateur: majagent.NewInstallateur(dossier, ""), Locale: config.Agent{FichierCles: filepath.Join(dossier, "absent")}}

	if err := l.mettreAJour(t.Context()); err == nil || !errors.Is(err, signature.ErrAbsente) || telecharge {
		t.Fatalf("sans signatures : %v (téléchargement : %v)", err, telecharge)
	}
	if demande == "" {
		t.Error("nouvelles signatures pas demandées")
	}
	if rep.Signatures, err = k.Signer(m.MessageSigne()); err != nil {
		t.Fatal(err)
	}
	if err := l.mettreAJour(t.Context()); err == nil || strings.Contains(err.Error(), "refusée") || !telecharge {
		t.Fatalf("avec signatures : %v (téléchargement : %v)", err, telecharge)
	}
}
