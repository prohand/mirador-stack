// SPDX-License-Identifier: GPL-3.0-or-later

package transparence

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

func TestTransparence(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if _, err := base.Migrer(ctx, db, ""); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	type cert struct {
		id    int
		noms  []string
		qui   string
		debut time.Time
	}
	var certs []cert
	statut, demandes := 200, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		demandes++
		if r.URL.Query().Get("domain") != "example.org" || r.URL.Query().Get("include_subdomains") != "true" {
			t.Errorf("demande : %s", r.URL)
		}
		w.WriteHeader(statut)
		apres, _ := strconv.Atoi(r.URL.Query().Get("after"))
		out := []map[string]any{}
		for _, c := range certs {
			if c.id > apres && len(out) < 2 { // pages de deux
				out = append(out, map[string]any{"id": strconv.Itoa(c.id), "dns_names": c.noms, "issuer": map[string]string{"friendly_name": c.qui},
					"not_before": c.debut, "not_after": c.debut.Add(90 * 24 * time.Hour)})
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	active := true
	domaines := []string{"example.org"}
	s := &Suivi{DB: db, Journal: slog.New(slog.DiscardHandler), Client: srv.Client(), URL: srv.URL, Domaines: func(context.Context) ([]string, error) { return domaines, nil }}
	tour := func(x time.Time) Domaine {
		t.Helper()
		for i := range 5 {
			if err := s.Tour(ctx, x.Add(time.Duration(i)*time.Minute), func() bool { return active }); err != nil {
				t.Fatal(err)
			}
		}
		m, err := Lire(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		return m["example.org"]
	}
	vieux := t0.Add(-20 * 24 * time.Hour)
	certs = []cert{{1, []string{"example.org", "www.example.org"}, "Let's Encrypt", vieux}, {2, []string{"example.org"}, "Let's Encrypt", vieux}, {3, []string{"Cloud.example.org", "autre.example.net"}, "ZeroSSL", vieux}}
	// Première lecture (deux pages, puis une vide) : tout est appris, rien n'est signalé.
	x := tour(t0)
	if demandes != 3 || x.Appris == 0 || x.Le == 0 || len(x.Nouveaux) != 0 || len(x.Noms) != 3 || len(x.Autorites) != 2 {
		t.Fatalf("%d demandes, %+v", demandes, x)
	}
	// Le lendemain : un renouvellement, un nouveau nom, une autorité inconnue.
	j := t0.Add(24 * time.Hour)
	certs = append(certs, cert{4, []string{"www.example.org"}, "Let's Encrypt", j}, cert{5, []string{"blog.example.org"}, "Let's Encrypt", j}, cert{6, []string{"example.org"}, "Autorité X", j})
	x = tour(j)
	if len(x.Nouveaux) != 2 || x.Nouveaux[0].Grave() || x.Nouveaux[0].Noms[0] != "blog.example.org" || !x.Nouveaux[1].Grave() || x.Nouveaux[1].Autorite != "Autorité X" {
		t.Fatalf("%+v", x.Nouveaux)
	}
	// Panne du service (SPEC § 629) : dite, l'ancien résultat et sa date
	// restent ; refait après 30 min, puis 1 h, 2 h… et ce n'est une panne à
	// montrer qu'au bout de deux jours.
	statut = 503
	j = j.Add(25 * time.Hour)
	n, lu := demandes, x.Lu
	if x = tour(j); x.Erreur != "Cert Spotter est en panne (réponse 503)" || len(x.Nouveaux) != 2 || demandes != n+1 || x.Lu != lu || x.EnPanne(j) {
		t.Fatalf("panne : %d, %+v", demandes-n, x)
	}
	if x = tour(j.Add(20 * time.Minute)); demandes != n+1 {
		t.Fatalf("refait trop tôt : %d", demandes-n)
	}
	if x = tour(j.Add(31 * time.Minute)); demandes != n+2 || x.Echecs != 2 {
		t.Fatalf("pas refait après 30 min : %d, %+v", demandes-n, x)
	}
	if x = tour(j.Add(62 * time.Minute)); demandes != n+2 {
		t.Fatalf("deuxième attente trop courte : %d", demandes-n)
	}
	if !x.EnPanne(j.Add(48*time.Hour)) || (Domaine{Erreur: "x", Echecs: 3}).EnPanne(j) || !(Domaine{Erreur: "x", Echecs: 4}).EnPanne(j) || (Domaine{}).EnPanne(j) {
		t.Fatal("panne qui dure")
	}
	// Limite du service : plus rien pendant une heure.
	statut = 429
	n = demandes
	if x = tour(j.Add(7 * time.Hour)); x.Erreur != messageLimite || demandes != n+1 {
		t.Fatalf("limite : %d, %+v", demandes-n, x)
	}
	statut = 200
	if x = tour(j.Add(9 * time.Hour)); x.Erreur != "" || x.Echecs != 0 || x.Le == 0 {
		t.Fatalf("reprise : %+v", x)
	}
	// Un mois après, l'alerte est oubliée.
	if x = tour(j.Add(40 * 24 * time.Hour)); len(x.Nouveaux) != 0 {
		t.Fatalf("oubli : %+v", x.Nouveaux)
	}
	// Domaine retiré : effacé, sans demande.
	domaines, n = nil, demandes
	if x = tour(j.Add(41 * 24 * time.Hour)); x.Le != 0 || demandes != n {
		t.Fatalf("retiré : %+v", x)
	}
	// Décoché pendant la lecture : rien n'est réécrit.
	domaines, active = []string{"example.org"}, false
	if x = tour(j.Add(42 * 24 * time.Hour)); x.Le != 0 {
		t.Fatalf("décoché : %+v", x)
	}
}

// Dix domaines nouveaux : jamais plus de huit demandes par heure.
func TestTransparenceLimite(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(t.Context(), db, ""); err != nil {
		t.Fatal(err)
	}
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { n++; _, _ = w.Write([]byte("[]")) }))
	defer srv.Close()
	var l []string
	for i := range 10 {
		l = append(l, fmt.Sprintf("d%d.example", i))
	}
	s := &Suivi{DB: db, Journal: slog.New(slog.DiscardHandler), Client: srv.Client(), URL: srv.URL, Domaines: func(context.Context) ([]string, error) { return l, nil }}
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	for i := range 59 {
		_ = s.Tour(t.Context(), t0.Add(time.Duration(i)*time.Minute), func() bool { return true })
	}
	if n != parHeure {
		t.Fatalf("%d demandes en une heure", n)
	}
	for i := range 59 {
		_ = s.Tour(t.Context(), t0.Add(time.Duration(61+i)*time.Minute), func() bool { return true })
	}
	if n != 10 {
		t.Fatalf("%d demandes en tout", n)
	}
}
