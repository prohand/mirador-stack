// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Serveur remis à une version d'avant : il refuse l'envoi une fois, puis plus.
func TestOrigineServeurRevenuEnArriere(t *testing.T) {
	refus, recus := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "origine") {
			refus++
			http.Error(w, "champ inconnu", http.StatusBadRequest)
			return
		}
		recus++
		w.Header().Set(protocole.EnteteWebErreurs, "1")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		ErreursWeb: func() protocole.TraficWebErreurs {
			return protocole.TraficWebErreurs{Lignes: []protocole.DirectLigne{{T: time.Now().UnixMilli(), Site: "a", Code: 502, Origine: protocole.OrigineMuette}}}
		}, GarderErreursWeb: func(bool) {}}
	l.webOrigine.Store(true)
	l.erreursWeb.Store(true)
	for range 3 {
		l.questionErreurs.Store(0)
		l.envoyerErreursWeb(context.Background())
	}
	if refus != 1 || recus != 2 {
		t.Errorf("%d refus, %d reçus", refus, recus)
	}
}

// « Qui a répondu » (SPEC § 599) ne part qu'à un serveur qui le comprend : un
// serveur d'avant refuse un champ inconnu, et tout le relevé avec.
func TestOrigineSelonServeur(t *testing.T) {
	for _, nouveau := range []bool{false, true} {
		vues := map[string]int{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if nouveau {
				w.Header().Set(protocole.EnteteWebOrigine, "1")
			}
			var ls []protocole.DirectLigne
			switch r.URL.Path {
			case protocole.CheminConfig:
				w.Header().Set(protocole.EnteteDirect, "30")
				w.Header().Set(protocole.EnteteDirectMode, "web,requetes")
				w.WriteHeader(http.StatusNotModified)
				return
			case protocole.CheminDirect:
				var d protocole.Direct
				_ = json.NewDecoder(r.Body).Decode(&d)
				ls = d.Web.Lignes
				w.Header().Set(protocole.EnteteDirect, "0")
			case protocole.CheminTraficWebErreurs:
				var e protocole.TraficWebErreurs
				_ = json.NewDecoder(r.Body).Decode(&e)
				ls = e.Lignes
				w.Header().Set(protocole.EnteteWebErreurs, "1")
			}
			for _, l := range ls {
				vues[r.URL.Path] += l.Origine
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		une := func() []protocole.DirectLigne {
			return []protocole.DirectLigne{{T: time.Now().UnixMilli(), Site: "a", Code: 502, Duree: 1, Origine: protocole.OrigineMuette, DureeApp: 1}}
		}
		l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
			releveDirect:     func(time.Time) protocole.Direct { return protocole.Direct{} },
			releveReseau:     func(time.Time) protocole.Direct { return protocole.Direct{Reseau: true} },
			Web:              func(a bool) *protocole.DirectWeb { return &protocole.DirectWeb{Requetes: true, Lignes: une()} },
			ErreursWeb:       func() protocole.TraficWebErreurs { return protocole.TraficWebErreurs{Lignes: une()} },
			GarderErreursWeb: func(bool) {}}
		r := &Recuperateur{URL: srv.URL + protocole.CheminConfig, Token: "t", Client: srv.Client(), DirectActif: l.enDirect.Load}
		if _, err := r.Recuperer(context.Background()); err != ErrInchange || r.WebOrigine != nouveau {
			t.Fatalf("configuration : %v, %v", r.WebOrigine, err)
		}
		l.directWeb.Store(true)
		l.webOrigine.Store(r.WebOrigine)
		l.enDirect.Store(true)
		l.boucleDirect(context.Background())
		l.erreursWeb.Store(true)
		l.envoyerErreursWeb(context.Background())
		veut := 0
		if nouveau {
			veut = protocole.OrigineMuette
		}
		if vues[protocole.CheminDirect] != veut || vues[protocole.CheminTraficWebErreurs] != veut {
			t.Errorf("serveur nouveau %v : %v", nouveau, vues)
		}
		srv.Close()
	}
}
