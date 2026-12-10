// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/stockage"
)

// Tests de la revue du 10/12 (SPEC § 181).

// Point 1 : valeur d'étiquette au-delà de 1024 octets, ou étiquettes d'une
// série au-delà de 2 Kio en tout : série ignorée, le reste du lot passe.
func TestEtiquettesTropGrosses(t *testing.T) {
	p := pbPoint(1, 1)
	longue := strings.Repeat("v", 1500) // acceptée avant (≤ 2048)
	var moyennes [][2]string            // 4 × 1000 octets : chacune permise, trop en tout
	moyennes = append(moyennes, [2]string{"__name__", "a"})
	for i := 0; i < 4; i++ {
		moyennes = append(moyennes, [2]string{"e" + strconv.Itoa(i), strings.Repeat("x", 1000)})
	}
	bonne := pbSerie([][2]string{{"__name__", "ok"}, {"cible", strings.Repeat("u", 500)}}, p) // sonde : cible ≤ 500
	for nom, s := range map[string][]byte{
		"valeur de 1500 octets": pbSerie([][2]string{{"__name__", "a"}, {"x", longue}}, p),
		"4 Kio d'étiquettes":    pbSerie(moyennes, p),
	} {
		series, ignorees, err := DecoderRemoteWrite(pbRequete(s, bonne), LimitesDecodageDefaut())
		if err != nil || ignorees != 1 || len(series) != 1 || series[0].Valeur("__name__") != "ok" {
			t.Errorf("%s : séries %d, ignorées %d, erreur %v", nom, len(series), ignorees, err)
		}
	}
	// InfluxDB : même plafond.
	lim := LimitesDecodageDefaut()
	var tags strings.Builder
	for i := 0; i < 4; i++ {
		fmt.Fprintf(&tags, ",t%d=%s", i, strings.Repeat("x", 1000))
	}
	corps := "cpu" + tags.String() + " v=1\ncpu,host=pc v=2\n"
	series, ignorees, err := DecoderInflux(strings.NewReader(corps), false, "", lim, reception)
	if err != nil || ignorees != 1 || len(series) != 1 {
		t.Errorf("influx : séries %d, ignorées %d, erreur %v", len(series), ignorees, err)
	}
}

// Point 1 : quota d'octets d'étiquettes par machine.
func TestQuotaOctetsParMachine(t *testing.T) {
	q := NouveauxQuotas(LimitesSeries{ParMachine: 100, ParNom: 100, Total: 1000, Inactivite: time.Hour, OctetsParMachine: 1000})
	grosse := func(i int) stockage.Serie { return serie("m", "id", strconv.Itoa(i), "v", strings.Repeat("x", 300)) }
	var lot []stockage.Serie
	for i := 0; i < 5; i++ {
		lot = append(lot, grosse(i))
	}
	gardees, refusees := q.Filtrer(1, lot, reception)
	if len(gardees) != 3 || refusees != 2 {
		t.Fatalf("quota d'octets : gardées %d, refusées %d", len(gardees), refusees)
	}
	// Séries connues : toujours acceptées ; une autre machine a son quota.
	if g, r := q.Filtrer(1, []stockage.Serie{grosse(0)}, reception); len(g) != 1 || r != 0 {
		t.Fatalf("série connue refusée")
	}
	if g, _ := q.Filtrer(2, []stockage.Serie{grosse(9)}, reception); len(g) != 1 {
		t.Fatalf("autre machine refusée")
	}
	// Séries oubliées : octets rendus.
	q.Nettoyer(reception.Add(2 * time.Hour))
	if g, _ := q.Filtrer(1, []stockage.Serie{grosse(7), grosse(8), grosse(9)}, reception.Add(2*time.Hour)); len(g) != 3 {
		t.Fatalf("après nettoyage : %d", len(g))
	}
}

// Point 1, de bout en bout : une requête aux étiquettes énormes reçoit 204
// (le format est bon), mais rien n'est rangé et les séries sont comptées.
func TestRequeteEtiquettesEnormes(t *testing.T) {
	b := nouveauBanc(t, nil)
	var series [][]byte
	for s := 0; s < 10; s++ {
		labels := [][2]string{{"__name__", "a"}}
		for e := 0; e < 60; e++ {
			labels = append(labels, [2]string{fmt.Sprintf("e%02d", e), fmt.Sprintf("%d-%s", s, strings.Repeat("x", 2000))})
		}
		series = append(series, pbSerie(labels, pbPoint(1, reception.UnixMilli())))
	}
	series = append(series, pbSerie([][2]string{{"__name__", "node_load1"}}, pbPoint(1, reception.UnixMilli())))
	if c := b.metriques(tokenPC, pbRequete(series...)); c != http.StatusNoContent {
		t.Fatal(c)
	}
	if len(b.mem.Series) != 1 || b.g.Compteurs.SeriesIgnorees.Load() != 10 {
		t.Fatalf("rangées %d, ignorées %d", len(b.mem.Series), b.g.Compteurs.SeriesIgnorees.Load())
	}
}

// Point 2 : places de décodage par machine.
func TestMaxDecodageMachine(t *testing.T) {
	for n, attendu := range map[int]int{1: 1, 4: 1, 8: 1, 15: 1, 16: 2, 24: 3, 100: 3} {
		if got := MaxDecodageMachine(n); got != attendu {
			t.Errorf("%d places : %d par machine, attendu %d", n, got, attendu)
		}
	}
}

func accueilPost(g *Ingestion, token, ip string) (int, func()) {
	r := httptest.NewRequest(http.MethodPost, protocole.CheminMetriques, strings.NewReader("x"))
	r.RemoteAddr = ip + ":4000"
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	_, liberer, ok := g.Accueillir(w, r)
	if ok {
		return http.StatusOK, liberer
	}
	return w.Code, nil
}

func TestUnePlaceDeDecodageParMachine(t *testing.T) {
	b := nouveauBanc(t, func(o *Options) { o.MaxSimultanees = 4 })
	b.g.places.attenteMachine = 100 * time.Millisecond // test rapide
	c, libererA := accueilPost(b.g, tokenPC, "192.0.2.1")
	if c != http.StatusOK {
		t.Fatal(c)
	}
	// Une 2e requête de la même machine (corps lent du token volé) : refus
	// après une courte attente, et pas plus de places prises.
	if c, _ := accueilPost(b.g, tokenPC, "192.0.2.1"); c != http.StatusServiceUnavailable {
		t.Fatalf("2e place de la même machine : %d", c)
	}
	// Les autres machines ont encore 3 places.
	c, libererB := accueilPost(b.g, tokenCollecteur, "192.0.2.2")
	if c != http.StatusOK {
		t.Fatalf("autre machine : %d", c)
	}
	libererB()
	libererA()
	if b.g.places.prises != 0 || len(b.g.places.parMachine) != 0 {
		t.Fatalf("places non rendues : %d, %v", b.g.places.prises, b.g.places.parMachine)
	}
}

// Point 2 : métriques et logs de la même machine arrivés ensemble : le
// second attend le premier (sans tenir de place pendant l'attente).
func TestAttentePlaceMachine(t *testing.T) {
	b := nouveauBanc(t, func(o *Options) { o.MaxSimultanees = 2 })
	b.g.places.attenteMachine = 2 * time.Second
	_, libererA := accueilPost(b.g, tokenPC, "192.0.2.1")
	var wg sync.WaitGroup
	wg.Add(1)
	var code int
	go func() {
		defer wg.Done()
		var liberer func()
		code, liberer = accueilPost(b.g, tokenPC, "192.0.2.1")
		if liberer != nil {
			liberer()
		}
	}()
	time.Sleep(100 * time.Millisecond)
	// Pendant l'attente, l'autre place reste libre pour une autre machine.
	c, libererB := accueilPost(b.g, tokenCollecteur, "192.0.2.2")
	if c != http.StatusOK {
		t.Fatalf("place prise pendant l'attente : %d", c)
	}
	libererB()
	libererA()
	wg.Wait()
	if code != http.StatusOK {
		t.Fatalf("requête en attente : %d", code)
	}
}

// Point 6 : heure absurde (débordement) refusée comme une horloge trop
// décalée (409 : l'agent garde son lot).
func TestHeureAbsurde(t *testing.T) {
	b := nouveauBanc(t, nil)
	corps := requeteSimple(reception.UnixMilli())
	for _, v := range []string{"-9223372036854775808", "9223372036854775807", "0",
		strconv.FormatInt(reception.AddDate(-11, 0, 0).UnixMilli(), 10)} {
		if c := b.metriques(tokenPC, corps, protocole.EnteteHeure, v); c != http.StatusConflict {
			t.Errorf("heure %s : %d", v, c)
		}
	}
	if len(b.mem.Series) != 0 {
		t.Errorf("séries rangées : %d", len(b.mem.Series))
	}
	h := LimitesHorlogeDefaut()
	if dec, _ := h.Juger(time.UnixMilli(-9223372036854775808), reception); dec != HeureRefuse {
		t.Errorf("Juger : %d", dec)
	}
}
