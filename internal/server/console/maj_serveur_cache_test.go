// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
)

// Page quittée avant la réponse de GitHub : la version lue sert quand même à
// la page suivante. Un échec n'est gardé qu'une minute (SPEC § 625).
func TestDerniereVersionPageQuittee(t *testing.T) {
	var appels, panne atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		appels.Add(1)
		if panne.Load() == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Location", "https://github.com/exemple/depot/releases/tag/v9.9.9")
		w.WriteHeader(http.StatusFound)
	}))
	defer gh.Close()
	c := &Console{sourceGitHub: flotte.SourceGitHub{Base: gh.URL}}
	ctx, quitter := context.WithCancel(t.Context())
	quitter()
	t0 := time.Now()
	c.derniereVersionServeur(ctx, "exemple/depot", t0, false)
	if v, e := c.derniereVersionServeur(t.Context(), "exemple/depot", t0.Add(time.Minute), false); v != "9.9.9" || e != "" || appels.Load() != 1 {
		t.Errorf("version %q, erreur %q, %d appels", v, e, appels.Load())
	}
	panne.Store(1)
	if _, e := c.derniereVersionServeur(t.Context(), "exemple/depot", t0.Add(2*time.Hour), false); e == "" {
		t.Error("panne de GitHub pas dite")
	}
	panne.Store(0)
	if v, e := c.derniereVersionServeur(t.Context(), "exemple/depot", t0.Add(2*time.Hour+2*time.Minute), false); v != "9.9.9" || e != "" {
		t.Errorf("après la panne : %q %q", v, e)
	}
}
