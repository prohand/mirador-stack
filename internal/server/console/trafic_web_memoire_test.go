// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
)

// Retour du 19/12, SPEC § 246 : coût de la page seule (les relevés des
// agents sont construits une fois, hors mesure ; les bancs BenchmarkSeconde*
// comptent aussi leur construction). 20 machines, relevés pleins, encodage
// du message compris.
func bancPage(b *testing.B, requetes bool) {
	h := direct.Nouveau()
	var l []suivieTW
	var ids []int64
	for i := 1; i <= direct.MaxMachinesReseau; i++ {
		l = append(l, suivieTW{"m" + strconv.Itoa(i), int64(i)})
		ids = append(ids, int64(i))
	}
	releves := make([]*protocole.DirectWeb, len(l))
	for i := range releves {
		if requetes {
			releves[i] = releveWebLignes(0, protocole.DirectRequetesLignes)
		} else {
			releves[i] = releveWebPlein(0)
		}
	}
	if requetes {
		h.AbonnerRequetes(ids, "")
	} else {
		h.AbonnerWeb(ids)
	}
	x := &lecteurRQ{k: cumulTW{pays: func(string) string { return "" }}}
	k := &cumulTW{pays: func(string) string { return "" }}
	dernier := make([]int64, len(l))
	t := time.Unix(1_800_000_000, 0)
	enc := json.NewEncoder(io.Discard)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t = t.Add(time.Second)
		b.StopTimer()
		for j, s := range l {
			h.Recevoir(s.id, protocole.Direct{T: t.UnixMilli(), Web: releves[j]})
		}
		b.StartTimer()
		var v any
		if requetes {
			s, _ := secondeRQTW(x, h, l, dernier, t)
			v = s
		} else {
			p, _ := secondeTW(k, h, l, dernier, t)
			v = p
		}
		if err := enc.Encode(v); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPageSecondeTW(b *testing.B) { bancPage(b, false) }
func BenchmarkPageSecondeRQ(b *testing.B) { bancPage(b, true) }

// Lignes réutilisées d'une seconde à l'autre : le message d'une seconde
// reste juste (ordre, nombre, échantillon) après une seconde plus chargée.
func TestRequetesTamponReutilise(t *testing.T) {
	h := direct.Nouveau()
	l := []suivieTW{{"m1", 1}}
	h.AbonnerRequetes([]int64{1}, "")
	x := &lecteurRQ{k: cumulTW{pays: func(string) string { return "" }}}
	dernier := make([]int64, 1)
	ts := time.Unix(1_800_000_000, 0)
	for i, n := range []int{protocole.DirectRequetesLignes, 3, 0, lignesMsgRQ + 5} {
		ts = ts.Add(time.Second)
		w := releveWebLignes(ts.UnixMilli(), n)
		for j := range w.Lignes {
			w.Lignes[j].T = ts.UnixMilli() - int64(n-j) // dans l'ordre du temps
			w.Lignes[j].Chemin = "/" + strconv.Itoa(i) + "/" + strconv.Itoa(j)
		}
		h.Recevoir(1, protocole.Direct{T: ts.UnixMilli(), Web: w})
		s, _ := secondeRQTW(x, h, l, dernier, ts)
		veut := min(n, lignesMsgRQ)
		if len(s.Lignes) != veut {
			t.Fatalf("seconde %d : %d lignes, attendu %d", i, len(s.Lignes), veut)
		}
		for j, li := range s.Lignes {
			if !strings.HasPrefix(li.Chemin, "/"+strconv.Itoa(i)+"/") {
				t.Fatalf("seconde %d : ligne %d d'une autre seconde (%s)", i, j, li.Chemin)
			}
			if j > 0 && li.T < s.Lignes[j-1].T {
				t.Fatalf("seconde %d : ordre perdu", i)
			}
		}
		if n > lignesMsgRQ && (!s.Ech || s.Lignes[0].Chemin != "/3/0") {
			t.Fatalf("échantillon : %v %s", s.Ech, s.Lignes[0].Chemin)
		}
	}
}

// Flux SSE : même format qu'avant (« event: », « data: » JSON sur une
// ligne, ligne vide).
func TestEnvoyerFluxFormat(t *testing.T) {
	w := httptest.NewRecorder()
	q := &req{w: w, r: httptest.NewRequest("GET", "/", nil)}
	_, envoyer := ouvrirFluxTW(q)
	if !envoyer("point", map[string]int{"n": 1}) || !envoyer("fin", map[string]string{"raison": "<15 min>"}) {
		t.Fatal("envoi refusé")
	}
	veut := "event: point\ndata: {\"n\":1}\n\nevent: fin\ndata: {\"raison\":\"\\u003c15 min\\u003e\"}\n\n"
	if w.Body.String() != veut {
		t.Fatalf("%q", w.Body.String())
	}
}
