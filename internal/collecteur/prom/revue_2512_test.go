// SPDX-License-Identifier: GPL-3.0-or-later

package prom

import (
	"sort"
	"strings"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// Revue du 25/12, n° 56 : étiquettes que le serveur refuserait sans que le
// collecteur le dise. Noms libres trouvés comme Prometheus ; le reste est
// compté comme coupé.
func TestEtiquettesExportees(t *testing.T) {
	page := `a{instance="pg:9091",exported_instance="app1"} 1
b{exported_job="x",exported_exported_job="y",job="z",v="1"} 2
double{v="1",v="2"} 3
deuxpoints{a:b="1"} 4
`
	b := metrics.NewBatch(8, nil)
	bl, err := Analyser(strings.NewReader(page), b, nil, 100)
	if err != nil || bl.Series != 2 || bl.Coupees != 2 || len(b.Samples) != 2 {
		t.Fatalf("%+v, %v", bl, err)
	}
	for i, attendu := range []string{
		"exported_exported_instance=pg:9091 exported_instance=app1",
		"exported_exported_exported_job=z exported_exported_job=y exported_job=x v=1",
	} {
		s := b.Samples[i]
		var l []string
		for _, e := range s.Labels[:s.N] {
			l = append(l, e.Name+"="+e.Value)
		}
		if sort.Strings(l); strings.Join(l, " ") != attendu {
			t.Errorf("%s : %v", s.Name, l)
		}
	}
}
