// SPDX-License-Identifier: GPL-3.0-or-later

package portsinternet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

func TestTour(t *testing.T) {
	ctx, d := t.Context(), t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	regler := func(v string) {
		if _, err := db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test') ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, cleReglage, v); err != nil {
			t.Fatal(err)
		}
	}
	const ip = "203.0.113.7"
	var mu sync.Mutex
	ouverts, essais, sansRoute, muet := map[int]bool{}, map[int]int{}, false, false
	s := &Suivi{DB: db, Journal: slog.New(slog.DiscardHandler), EnEcoute: func(context.Context) []int { return []int{4711, 22, 0, 70000} },
		Connecter: func(_ context.Context, cible string) error {
			_, p, _ := net.SplitHostPort(cible)
			n, _ := strconv.Atoi(p)
			mu.Lock()
			defer mu.Unlock()
			essais[n]++
			if sansRoute {
				return &net.OpError{Err: syscall.ENETUNREACH}
			}
			if ouverts[n] {
				return nil
			}
			if muet {
				return errors.New("délai dépassé")
			}
			return &net.OpError{Err: syscall.ECONNREFUSED}
		}}
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	tour := func(dt time.Duration, force bool) string {
		t.Helper()
		if err := s.Tour(ctx, t0.Add(dt), force); err != nil {
			t.Fatal(err)
		}
		m, err := Resultats(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		r, ok := m[ip]
		if !ok {
			return "rien"
		}
		var l []string
		for _, p := range r.Ouverts() {
			x := strconv.Itoa(p.Port)
			if p.Nouveau(t0.Add(dt)) {
				x += "!"
			}
			l = append(l, x)
		}
		return strings.TrimSpace(strings.Join(l, " ") + " " + r.Erreur)
	}
	voulu := func(quoi, a, b string) {
		t.Helper()
		if a != b {
			t.Errorf("%s : %q, voulu %q", quoi, a, b)
		}
	}
	voulu("rien de réglé", tour(0, true), "rien")
	if len(essais) != 0 {
		t.Fatal("essais sans adresse")
	}
	regler(`["` + ip + `"]`)
	ouverts[22], ouverts[4711] = true, true
	voulu("premier essai : rien de nouveau", tour(0, false), "22 4711")
	if essais[22] != 1 || essais[3306] != 1 {
		t.Errorf("essais : %v", essais)
	}
	ouverts[3306] = true
	voulu("pas encore un jour", tour(2*time.Hour, false), "22 4711")
	voulu("demandé, trop tôt", tour(30*time.Second, true), "22 4711")
	voulu("demandé", tour(3*time.Hour, true), "22 3306! 4711")
	delete(ouverts, 4711)
	voulu("un jour après", tour(28*time.Hour, false), "22 3306")
	ouverts[4711] = true
	voulu("rouvert : déjà connu", tour(53*time.Hour, false), "22 3306 4711")
	sansRoute = true
	voulu("pas de route : dernier résultat gardé", tour(78*time.Hour, false), "22 3306 4711 le serveur ne peut pas joindre cette adresse (pas d'IPv6 ?)")
	sansRoute = false
	for i := range 65536 {
		ouverts[i] = true
	}
	if r := tour(103*time.Hour, false); !strings.HasPrefix(r, "22 3306 4711 répond sur presque tous") {
		t.Errorf("tout ouvert : %q", r)
	}
	// Port refermé puis essai raté : il ne revient pas.
	clear(ouverts)
	ouverts[22] = true
	voulu("refermés", tour(128*time.Hour, false), "22")
	sansRoute = true
	voulu("refermés, puis pas de route", tour(153*time.Hour, false), "22 le serveur ne peut pas joindre cette adresse (pas d'IPv6 ?)")
	sansRoute = false
	ouverts[3306] = true
	voulu("rouvert plus de trois jours après", tour(178*time.Hour, false), "22 3306!")
	// Plus aucune réponse : panne, ou tout fermé ? Un second essai tranche.
	delete(ouverts, 3306)
	voulu("refermé", tour(179*time.Hour, true), "22")
	muet = true
	clear(ouverts)
	voulu("panne", tour(203*time.Hour, false), "22 aucune réponse : nouvel essai dans une heure")
	voulu("panne, trop tôt", tour(203*time.Hour+30*time.Minute, true), "22 aucune réponse : nouvel essai dans une heure")
	muet, ouverts[22] = false, true
	voulu("revenu", tour(205*time.Hour, false), "22")
	muet = true
	clear(ouverts)
	tour(230*time.Hour, false)
	voulu("fermé, confirmé", tour(231*time.Hour, false), "")
	if m, err := Resultats(ctx, db); err != nil || !m[ip].Silence || m[ip].Muet != 0 {
		t.Errorf("silence confirmé : %+v (%v)", m[ip], err)
	}
	regler(`["10.0.0.1"]`)
	clear(essais)
	voulu("adresse retirée", tour(300*time.Hour, false), "rien")
	if len(essais) != 0 {
		t.Error("adresse privée essayée")
	}
}

// Le vrai connecteur refuse la boucle locale et les réseaux privés.
func TestConnecterRefuse(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := (&Suivi{}).connecter(t.Context(), l.Addr().String()); err == nil || !strings.Contains(err.Error(), "refusée") {
		t.Errorf("%v", err)
	}
}

func TestValider(t *testing.T) {
	if l, err := Valider([]string{"203.0.113.7", "::ffff:203.0.113.7", "2001:db8::1"}); err != nil || len(l) != 2 {
		t.Errorf("%v %v", l, err)
	}
	if l, err := Valider([]string{"9.9.9.9", "::ffff:9.9.9.9"}); err != nil || len(l) != 1 {
		t.Errorf("%v %v", l, err)
	}
	for _, x := range []string{"127.0.0.1", "10.0.0.1", "exemple.fr", "9.9.9.0/24", "fe80::1", "100.64.0.1"} {
		if _, err := Valider([]string{x}); err == nil {
			t.Errorf("%s accepté", x)
		}
	}
	var trop []string
	for i := range MaxAdresses + 1 {
		trop = append(trop, fmt.Sprintf("9.9.9.%d", i))
	}
	if _, err := Valider(trop); err == nil {
		t.Error("trop d'adresses")
	}
	if len(portsConnus) > 200 {
		t.Errorf("%d ports", len(portsConnus))
	}
}
