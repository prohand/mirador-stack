// SPDX-License-Identifier: GPL-3.0-or-later

package geoip

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"slices"
	"testing"
	"time"
)

// Revue du 25/12, n° 69 : le 1er du mois, la base du mois n'est pas encore
// publiée. Celle du mois d'avant était prise pour celle du mois, et la bonne
// n'arrivait que le mois suivant.
func TestBaseDuMoisReessayee(t *testing.T) {
	var demandes []string
	publiee, panne := false, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := path.Base(r.URL.Path)
		demandes = append(demandes, m)
		switch {
		case panne:
			http.Error(w, "panne", http.StatusBadGateway)
		case m == "2026-12" && !publiee:
			http.NotFound(w, r)
		default:
			_, _ = w.Write(baseTest())
		}
	}))
	defer srv.Close()
	b := &Base{Dossier: t.TempDir(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)), Adresse: srv.URL + "/%s"}
	verifier := func(quand string, veut ...string) {
		t.Helper()
		if !slices.Equal(demandes, veut) {
			t.Errorf("%s : %v demandées, attendu %v", quand, demandes, veut)
		}
		demandes = nil
	}
	t0 := time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC)
	b.Demander()
	b.Tour(context.Background(), t0, true)
	verifier("1er, minuit", "2026-12", "2026-11")
	b.Tour(context.Background(), t0.Add(7*time.Hour), true)
	verifier("7 h plus tard, sans reprendre novembre", "2026-12")
	if f, _, e := b.Etat(); e != "" || f.UTC().Format("2006-01") != "2026-11" {
		t.Errorf("état : %s, erreur %q", f, e)
	}
	panne = true
	b.Tour(context.Background(), t0.Add(14*time.Hour), true)
	verifier("site en panne", "2026-12")
	if _, _, e := b.Etat(); e == "" {
		t.Error("panne pas dite")
	}
	panne, publiee = false, true
	b.Tour(context.Background(), t0.Add(15*time.Hour), true)
	verifier("publiée", "2026-12")
	if f, _, e := b.Etat(); e != "" || f.UTC().Format("2006-01") != "2026-12" {
		t.Errorf("état : %s, erreur %q", f, e)
	}
	b.Tour(context.Background(), t0.Add(30*time.Hour), true)
	verifier("déjà là")
	b.Tour(context.Background(), t0.Add(31*24*time.Hour), true)
	verifier("janvier", "2027-01")
}

// Même famille que le n° 5 : case décochée pendant un téléchargement. La base
// ne revient pas sur le disque, et aucune erreur n'est notée.
func TestDecocheePendantTelechargement(t *testing.T) {
	var b *Base
	echec := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.Supprimer()
		if echec {
			http.Error(w, "panne", http.StatusBadGateway)
			return
		}
		_, _ = w.Write(baseTest())
	}))
	defer srv.Close()
	for _, echec = range []bool{false, true} {
		b = &Base{Dossier: t.TempDir(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)), Adresse: srv.URL + "/%s"}
		b.Demander()
		b.Tour(context.Background(), time.Now(), true)
		if l, _ := os.ReadDir(b.Dossier); len(l) != 0 {
			t.Errorf("échec %v : %s revenu après la suppression", echec, l[0].Name())
		}
		if _, _, e := b.Etat(); e != "" {
			t.Errorf("échec %v : erreur notée %q", echec, e)
		}
	}
	// Une demande faite avant de décocher ne télécharge plus rien.
	b.Demander()
	b.Supprimer()
	if _, demande := b.Essais(); demande {
		t.Error("téléchargement encore demandé")
	}
	if _, err := os.Stat(b.chemin()); !errors.Is(err, os.ErrNotExist) {
		t.Error("base présente")
	}
}
