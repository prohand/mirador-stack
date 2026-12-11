// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

const neufTest = "nouveau-token-de-test-0123456789abcdef"

// Renouvellement côté agent (SPEC § 196) : 204 rien ; 200 → token écrit
// (atomique, 0600) puis relance sur place ; 404 → plus de demande ; réponse
// mal formée → l'ancien est gardé.
func TestDemanderToken(t *testing.T) {
	var code atomic.Int32
	var corps atomic.Value
	corps.Store(`{"token":"` + neufTest + `"}`)
	var demandes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != protocole.CheminToken || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer ancien-token-0123456789" {
			http.Error(w, "inattendu", http.StatusTeapot)
			return
		}
		demandes.Add(1)
		w.WriteHeader(int(code.Load()))
		if code.Load() == http.StatusOK {
			_, _ = io.WriteString(w, corps.Load().(string))
		}
	}))
	defer srv.Close()
	dossier := t.TempDir()
	fichier := filepath.Join(dossier, "token")
	if err := os.WriteFile(fichier, []byte("ancien-token-0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var raison string
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL, FichierToken: fichier}, Token: "ancien-token-0123456789", Client: srv.Client(),
		Journal: slog.New(slog.NewTextHandler(io.Discard, nil)), Redemarrer: func(r string) { raison = r }}
	lire := func() string {
		b, _ := os.ReadFile(fichier)
		return strings.TrimSpace(string(b))
	}
	ctx := context.Background()

	code.Store(http.StatusNoContent)
	if fini, err := l.demanderToken(ctx); fini || err != nil || lire() != "ancien-token-0123456789" || raison != "" {
		t.Fatalf("204 : fini=%v err=%v", fini, err)
	}
	// Réponses mal formées : l'ancien reste.
	code.Store(http.StatusOK)
	for _, mauvais := range []string{`{"token":"court"}`, `{"token":"avec espace 0123456789abcdef"}`, `pas du json`} {
		corps.Store(mauvais)
		if _, err := l.demanderToken(ctx); err == nil || lire() != "ancien-token-0123456789" {
			t.Errorf("%s : err=%v, fichier %q", mauvais, err, lire())
		}
	}
	corps.Store(`{"token":"` + neufTest + `"}`)
	fini, err := l.demanderToken(ctx)
	if !fini || err != nil || lire() != neufTest || raison != RaisonToken || !SurPlace(raison) {
		t.Fatalf("200 : fini=%v err=%v fichier=%q raison=%q", fini, err, lire(), raison)
	}
	if info, _ := os.Stat(fichier); info.Mode().Perm() != 0o600 {
		t.Errorf("droits %v", info.Mode().Perm())
	}
	if restes, _ := filepath.Glob(filepath.Join(dossier, ".*")); len(restes) != 0 {
		t.Errorf("fichiers temporaires restés : %v", restes)
	}
	// Serveur d'avant le § 196.
	code.Store(http.StatusNotFound)
	if fini, err := l.demanderToken(ctx); !fini || err != nil {
		t.Errorf("404 : fini=%v err=%v", fini, err)
	}
	// Dossier non modifiable (token posé par l'administrateur) : pas de
	// demande. Root écrit partout : vérifié seulement sans root.
	if os.Geteuid() != 0 {
		avant := demandes.Load()
		if err := os.Chmod(dossier, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dossier, 0o700) //nolint:errcheck // nettoyage
		if fini, _ := l.demanderToken(ctx); !fini || demandes.Load() != avant {
			t.Error("demande faite alors que le token ne peut pas être remplacé")
		}
	}
}
