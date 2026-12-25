// SPDX-License-Identifier: GPL-3.0-or-later

package malveillants

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// n° 5 : réglage décoché pendant un téléchargement. Une erreur arrêtait tout
// le serveur (écriture dans une table vide), une réussite reposait le fichier
// effacé.
func TestCoupeesPendantUnTelechargement(t *testing.T) {
	for _, reussi := range []bool{false, true} {
		var l *Liste
		l = &Liste{Dossier: t.TempDir(), Journal: slog.New(slog.DiscardHandler),
			Sources: []Source{{Cle: "a", Nom: "A", URL: "https://a.exemple.org/l"}, {Cle: "b", Nom: "B", URL: "https://b.exemple.org/l"}},
			Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				l.Supprimer()
				if !reussi {
					return nil, errors.New("coupure")
				}
				return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(strings.NewReader("203.0.113.7\n"))}, nil
			})}}
		l.Tour(context.Background(), time.Now(), true)
		if fs, _ := os.ReadDir(l.Dossier); len(fs) != 0 || l.Actives() {
			t.Errorf("réussi=%v : %d fichier(s) reposé(s), en mémoire %v", reussi, len(fs), l.Actives())
		}
	}
}

// Même famille : l'erreur d'un essai raté restait affichée après une réussite
// quand les autres listes mettaient plus d'une minute à venir.
func TestErreurEffaceeApresReussite(t *testing.T) {
	enPanne := true
	l := &Liste{Dossier: t.TempDir(), Journal: slog.New(slog.DiscardHandler)}
	l.Sources = []Source{{Cle: "a", Nom: "A", URL: "https://a.exemple.org/l"}, {Cle: "b", Nom: "B", URL: "https://b.exemple.org/l"}}
	l.Client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if enPanne {
			return nil, errors.New("coupure")
		}
		if r.URL.Host == "b.exemple.org" { // longue à venir : la première a déjà 2 min
			vieux := time.Now().Add(-2 * time.Minute)
			_ = os.Chtimes(l.chemin(l.Sources[0]), vieux, vieux)
		}
		return &http.Response{StatusCode: 200, Request: r, Body: io.NopCloser(strings.NewReader("203.0.113.7\n"))}, nil
	})}
	l.Tour(context.Background(), time.Now(), true)
	enPanne = false
	l.Demander()
	l.Tour(context.Background(), time.Now(), true)
	for _, e := range l.Etats() {
		if e.Erreur != "" || e.N != 1 {
			t.Errorf("état : %+v", e)
		}
	}
}
