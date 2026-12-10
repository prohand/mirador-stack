// SPDX-License-Identifier: GPL-3.0-or-later

package jsonborne

import (
	"bytes"
	"encoding/json"
	"runtime"
	"testing"
)

func TestListeBornee(t *testing.T) {
	l, err := Liste[int]([]byte(` [1, 2, 3, 4, 5] `), 3)
	if err != nil || len(l) != 3 || l[2] != 3 {
		t.Fatalf("%v %v", l, err)
	}
	if l, err := Liste[int]([]byte(`null`), 3); err != nil || l != nil {
		t.Fatalf("null : %v %v", l, err)
	}
	if _, err := Liste[int]([]byte(`{"a":1}`), 3); err == nil {
		t.Fatal("objet accepté comme liste")
	}
	// Éléments jetés mal formés : l'erreur remonte quand même.
	if _, err := Liste[int]([]byte(`[1, 2, {"a":]`), 1); err == nil {
		t.Fatal("JSON invalide accepté")
	}
	// Éléments jetés de toute forme (objets, listes, textes, null).
	l2, err := Liste[string]([]byte(`["a", {"x":[1,2]}, [3], "b", null]`), 1)
	if err != nil || len(l2) != 1 || l2[0] != "a" {
		t.Fatalf("%v %v", l2, err)
	}
}

// SPEC § 181 (revue du 10/12) : 16 Mio de « {} » ne doivent pas remplir le
// tas (avant : ~2,9 Gio pour une liste sans borne).
func TestListeEnormeSansMemoire(t *testing.T) {
	taille := 16 << 20
	if avecCourse {
		taille = 1 << 20 // -race : ~70 fois plus lent
	}
	corps := make([]byte, 0, taille+8)
	corps = append(corps, '[')
	for len(corps) < taille {
		corps = append(corps, "{},"...)
	}
	corps = append(corps, "{}]"...)
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	dec := json.NewDecoder(bytes.NewReader(corps))
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	n := 0
	err := Elements(dec, 100, func(struct{ A string }) { n++ })
	runtime.ReadMemStats(&m1)
	if err != nil || n != 100 {
		t.Fatalf("err=%v n=%d", err, n)
	}
	if alloue := m1.TotalAlloc - m0.TotalAlloc; alloue > 4<<20 && !avecCourse {
		t.Errorf("décodage : %.1f Mio alloués", float64(alloue)/(1<<20))
	}
}
