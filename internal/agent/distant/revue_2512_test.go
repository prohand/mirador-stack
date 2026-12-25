// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// N° 60 : un enrôlement qui n'aboutit pas est écrit au journal, une fois par
// cause, sans le jeton.
func TestRevue2512EnrolementAuJournal(t *testing.T) {
	var appels atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch n := appels.Add(1); {
		case n <= 3:
			w.WriteHeader(http.StatusBadGateway)
		case n <= 5: // connexion coupée : le port local change à chaque essai
			c, _, _ := w.(http.Hijacker).Hijack()
			_ = c.Close()
		default:
			_ = json.NewEncoder(w).Encode(protocole.ReponseEnrolement{Statut: protocole.Approuve, Token: strings.Repeat("t", 48)})
		}
	}))
	defer srv.Close()
	var b bytes.Buffer
	const jeton = "jeton-usage-unique"
	e := &Enrolement{URL: srv.URL, Jeton: jeton, NomPropose: "srv-test", FichierToken: filepath.Join(t.TempDir(), "token"),
		Client: srv.Client(), AttenteMin: time.Millisecond, Journal: slog.New(slog.NewTextHandler(&b, nil))}
	ctx, annuler := context.WithTimeout(context.Background(), 5*time.Second)
	defer annuler()
	if err := e.Executer(ctx); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(b.String(), "level=WARN"); n != 2 || !strings.Contains(b.String(), "HTTP 502") {
		t.Errorf("%d avertissements, attendu 2 (un par cause) :\n%s", n, b.String())
	}
	if !strings.Contains(b.String(), "serveur joint") {
		t.Errorf("retour du serveur non écrit :\n%s", b.String())
	}
	if strings.Contains(b.String(), jeton) || strings.Contains(b.String(), strings.Repeat("t", 48)) {
		t.Error("secret au journal")
	}
}
