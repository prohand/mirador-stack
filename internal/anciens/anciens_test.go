// SPDX-License-Identifier: GPL-3.0-or-later

package anciens

import (
	"fmt"
	"testing"
	"time"
)

// Mémoire bornée en nombre et en durée ; ce qui est en service l'emporte.
func TestMemoireBornee(t *testing.T) {
	h := time.Unix(1_800_000_000, 0)
	m := Suite(nil, map[string]string{"a": "1", "b": "2"}, map[string]string{"b": "2"}, h, 10)
	if len(m) != 1 || m["a"].Valeur != "1" || m["a"].Le != h.Unix() {
		t.Fatalf("a retiré : %v", m)
	}
	if c := Connus(map[string]string{"a": "neuf"}, m, h); c["a"] != "neuf" {
		t.Errorf("en service d'abord : %v", c)
	}
	// Encore là : la date est celle du retrait, pas celle du dernier passage.
	m = Suite(m, map[string]string{"b": "2"}, map[string]string{"b": "2"}, h.Add(29*24*time.Hour), 10)
	if m["a"].Le != h.Unix() || Connus(nil, m, h.Add(29*24*time.Hour))["a"] != "1" {
		t.Errorf("29 jours : %v", m)
	}
	tard := h.Add(Duree + time.Minute)
	if len(Connus(nil, m, tard)) != 0 || Suite(m, nil, nil, tard, 10) != nil {
		t.Error("plus de 30 jours : encore connu")
	}
	// Horloge revenue en arrière : la date future ne garde pas plus longtemps.
	if m = Suite(m, nil, nil, h.Add(-48*time.Hour), 10); m["a"].Le != h.Add(-48*time.Hour).Unix() {
		t.Errorf("date future gardée : %v", m)
	}
	// Trop : les plus récentes restent.
	m = nil
	for i := range 20 {
		m = Suite(m, map[string]string{fmt.Sprint(i): "x"}, nil, h.Add(time.Duration(i)*time.Minute), 5)
	}
	if len(m) != 5 || m["19"].Valeur != "x" || m["15"].Valeur != "x" {
		t.Errorf("borne : %v", m)
	}
}
