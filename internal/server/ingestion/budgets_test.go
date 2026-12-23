// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/stockage"
)

// Budgets par machine et par série (SPEC § 303).

func pointsTest(n int, debut int64) []stockage.Point {
	p := make([]stockage.Point, n)
	for i := range p {
		p[i] = stockage.Point{T: debut + int64(i), V: 1}
	}
	return p
}

func TestPointsParSerie(t *testing.T) {
	q := NouveauxQuotas(LimitesSeriesDefaut())
	t0 := time.Unix(1_800_000_000, 0)
	lot := func(n int) []stockage.Serie {
		return []stockage.Serie{{Labels: []stockage.Label{{Nom: "__name__", Valeur: "node_load1"}}, Points: pointsTest(n, 0)}}
	}
	g, refusees, trop := q.filtrer(1, false, lot(PointsRafaleDefaut+500), t0)
	if len(g) != 1 || len(g[0].Points) != PointsRafaleDefaut || refusees != 0 || trop != 500 {
		t.Fatalf("premier lot : %d séries, %d refusées, %d points écartés", len(g), refusees, trop)
	}
	// Les plus récents sont gardés.
	if g[0].Points[len(g[0].Points)-1].T != PointsRafaleDefaut+499 {
		t.Error("points récents écartés")
	}
	if g, _, trop := q.filtrer(1, false, lot(10), t0); len(g) != 0 || trop != 10 {
		t.Errorf("réserve vide : %d séries, %d points écartés", len(g), trop)
	}
	// Un relevé toutes les 30 s passe toujours, même réserve vide.
	for i := 1; i <= 100; i++ {
		if g, _, trop := q.filtrer(1, false, lot(1), t0.Add(time.Duration(i)*30*time.Second)); len(g) != 1 || trop != 0 {
			t.Fatalf("relevé %d écarté", i)
		}
	}
	// Une autre machine n'est pas gênée.
	if g, _, trop := q.filtrer(2, false, lot(2880), t0); len(g) != 1 || trop != 0 {
		t.Error("autre machine gênée")
	}
}

func TestBudgetPointsMachine(t *testing.T) {
	b := nouveauBanc(t, nil)
	b.g.points.agent = NouveauLimiteur(1, 5, 100)
	corps := func(n int) []byte {
		var s [][]byte
		for i := range n {
			s = append(s, pbSerie([][2]string{{"__name__", "node_load1"}, {"i", strconv.Itoa(i)}}, pbPoint(1, b.heure.UnixMilli())))
		}
		return pbRequete(s...)
	}
	if c := b.metriques(tokenPC, corps(8)); c != http.StatusNoContent {
		t.Fatal(c)
	}
	n := len(b.mem.Series)
	w := b.envoyer(protocole.CheminMetriques, tokenPC, "snappy", corps(8))
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || len(b.mem.Series) != n {
		t.Fatalf("budget vide : %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	// Une autre machine passe ; la première aussi, plus tard.
	if c := b.metriques(tokenCollecteur, corps(8)); c != http.StatusNoContent {
		t.Errorf("autre machine : %d", c)
	}
	b.heure = b.heure.Add(10 * time.Second)
	if c := b.metriques(tokenPC, corps(1)); c != http.StatusNoContent {
		t.Errorf("après l'attente : %d", c)
	}
}

func TestBudgetTexteLogs(t *testing.T) {
	b := nouveauBanc(t, nil)
	b.g.octetsLogs.agent = NouveauLimiteur(100, 500, 100)
	envoyer := func(token string) int {
		return b.envoyer(protocole.CheminLogs, token, "gzip", lotLogs(60, "pc", b.heure)).Code
	}
	if c := envoyer(tokenPC); c != http.StatusNoContent {
		t.Fatal(c)
	}
	if c := envoyer(tokenPC); c != http.StatusTooManyRequests {
		t.Fatalf("budget vide : %d", c)
	}
	if n := b.g.Compteurs.LignesRefusees.Load(); n != 60 {
		t.Errorf("lignes refusées : %d", n)
	}
	if c := envoyer(tokenCollecteur); c != http.StatusNoContent {
		t.Errorf("autre machine : %d", c)
	}
	b.heure = b.heure.Add(5 * time.Minute)
	if c := envoyer(tokenPC); c != http.StatusNoContent {
		t.Errorf("après l'attente : %d", c)
	}
}

// Les budgets laissent passer le plus gros usage prévu, coupure comprise :
// file de l'agent pleine (19 h) à la reconnexion.
func TestBudgetsLarges(t *testing.T) {
	const relevesFile = 19 * 120 // 19 h, un toutes les 30 s
	if n := 1500 * relevesFile; n > pointsReserveAgent {
		t.Errorf("agent : rattrapage de %d points, réserve %d", n, pointsReserveAgent)
	}
	d := LimitesSeriesDefaut()
	if n := (d.ParMachine + d.Sondes) * relevesFile; n > pointsReserveCollecteur {
		t.Errorf("collecteur : rattrapage de %d points, réserve %d", n, pointsReserveCollecteur)
	}
	if n := (d.ParMachine + d.Sondes) / 30; n > pointsSecondeCollecteur {
		t.Errorf("collecteur : %d points par seconde", n)
	}
}
