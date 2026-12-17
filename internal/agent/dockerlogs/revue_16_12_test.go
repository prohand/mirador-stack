// SPDX-License-Identifier: GPL-3.0-or-later

package dockerlogs

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fauxDockerRevue : API minimale. Conteneur « ancien » vu dès la première
// passe ; « neuf » (démarré entre les deux passes) et « revenu » (démarré
// bien avant, absent de la première liste) apparaissent à la deuxième.
type fauxDockerRevue struct {
	mu      sync.Mutex
	passe   int
	demarre map[string]time.Time
	since   map[string]string
	flux    map[string][]byte // contenu du flux de logs (puis fin)
}

func (f *fauxDockerRevue) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := []string{idWeb}
	if f.passe > 0 {
		ids = append(ids, idNeuf, idRevenu)
	}
	switch {
	case r.URL.Path == "/containers/json":
		f.passe++
		var l []string
		for _, id := range ids {
			l = append(l, `{"Id":"`+id+`","Names":["/c`+id[:1]+`"]}`)
		}
		_, _ = w.Write([]byte("[" + strings.Join(l, ",") + "]"))
	case strings.HasSuffix(r.URL.Path, "/json"):
		id := strings.Split(r.URL.Path, "/")[2]
		_, _ = w.Write([]byte(`{"Config":{"Tty":false},"State":{"StartedAt":"` + f.demarre[id].Format(time.RFC3339Nano) + `"}}`))
	case strings.HasSuffix(r.URL.Path, "/logs"):
		id := strings.Split(r.URL.Path, "/")[2]
		f.since[id] = r.URL.Query().Get("since")
		_, _ = w.Write(f.flux[id])
	default:
		http.NotFound(w, r)
	}
}

const (
	idNeuf   = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	idRevenu = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
)

// sinceDe : « since » attendu pour une heure.
func sinceDe(t time.Time) string {
	return strconv.FormatFloat(float64(t.UnixNano())/1e9, 'f', 9, 64)
}

// Revue du 16/12, SPEC § 230 : un conteneur apparu entre deux passes est lu
// depuis son démarrage (ou depuis la passe précédente si elle est plus
// récente), et non depuis « maintenant » (ses premières lignes étaient
// perdues).
func TestConteneurNouveauDepuisDemarrage(t *testing.T) {
	passe1 := time.Date(2099, 1, 1, 10, 0, 0, 0, time.UTC)
	passe2 := passe1.Add(30 * time.Second)
	f := &fauxDockerRevue{since: map[string]string{}, flux: map[string][]byte{},
		demarre: map[string]time.Time{
			idWeb:    passe1.Add(-time.Hour),
			idNeuf:   passe1.Add(5 * time.Second), // démarré entre les deux passes
			idRevenu: passe1.Add(-2 * time.Hour),  // plus ancien que la passe précédente
		}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	s, err := NewSuiveur(srv.URL, func(time.Time, string, string, string) {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, annuler := context.WithCancel(context.Background())
	defer annuler()
	s.maintenant = func() time.Time { return passe1 }
	if err := s.synchroniser(ctx); err != nil {
		t.Fatal(err)
	}
	attendre(t, f, 1)
	s.maintenant = func() time.Time { return passe2 }
	if err := s.synchroniser(ctx); err != nil {
		t.Fatal(err)
	}
	attendre(t, f, 3)
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, attendu := range map[string]time.Time{
		idWeb:    passe1,                      // premier passage : pas de relecture du passé
		idNeuf:   passe1.Add(5 * time.Second), // depuis son démarrage
		idRevenu: passe1,                      // depuis la passe précédente
	} {
		if f.since[id] != sinceDe(attendu) {
			t.Errorf("conteneur %.1s : since=%s, attendu %s", id, f.since[id], sinceDe(attendu))
		}
	}
}

func attendre(t *testing.T, f *fauxDockerRevue, n int) {
	t.Helper()
	for i := 0; i < 400; i++ {
		f.mu.Lock()
		k := len(f.since)
		f.mu.Unlock()
		if k >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("moins de %d flux ouverts", n)
}

// Revue du 16/12, SPEC § 230 : en cours de lecture, une ligne de stderr un
// peu plus ancienne que la ligne de stdout d'avant, ou deux lignes à la
// même heure, ne sont pas jetées ; seule la ligne du point de reprise
// (renvoyée par Docker à la réouverture) l'est.
func TestLignesMemeHeureGardees(t *testing.T) {
	reprise := time.Date(2099, 1, 1, 10, 0, 0, 0, time.UTC)
	f := &fauxDockerRevue{since: map[string]string{}, demarre: map[string]time.Time{},
		flux: map[string][]byte{idWeb: append(append(append(
			trame(1, "2099-01-01T10:00:00Z déjà vue\n"),
			trame(1, "2099-01-01T10:00:02Z stdout\n")...),
			trame(2, "2099-01-01T10:00:01.5Z stderr un peu plus ancienne\n")...),
			trame(1, "2099-01-01T10:00:02Z même heure\n")...)}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	var recues []string
	s, err := NewSuiveur(srv.URL, func(_ time.Time, msg, _, _ string) { recues = append(recues, msg) },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s.depuis[idWeb] = reprise
	if err := s.lireFlux(context.Background(), idWeb, "web", false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(recues, "|"); got != "stdout|stderr un peu plus ancienne|même heure" {
		t.Errorf("lignes reçues : %q", got)
	}
	if want := time.Date(2099, 1, 1, 10, 0, 2, 0, time.UTC); !s.depuis[idWeb].Equal(want) {
		t.Errorf("reprise à %v, attendu %v", s.depuis[idWeb], want)
	}
}
