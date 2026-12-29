// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"fmt"
	"math"
	"net/http"
	"slices"
	"testing"
)

// SPEC § 523 : l'essai d'une sonde de collecteur est signalé après avoir été
// rangé ; pas celui d'un simple agent, ni une série sans point ou sans valeur.
func TestApresSonde(t *testing.T) {
	var dit []string
	b := nouveauBanc(t, func(o *Options) {
		o.ApresSonde = func(machine int64, sonde string, echecs int) {
			dit = append(dit, fmt.Sprintf("%d %s %d", machine, sonde, echecs))
		}
	})
	ms := reception.UnixMilli()
	serie := func(nom, sonde string, points ...[]byte) []byte {
		return pbSerie([][2]string{{"__name__", nom}, {"job", "sondes"}, {"instance", "collecteur-lan"}, {"sonde", sonde}}, points...)
	}
	corps := pbRequete(serie("mirador_sonde_echecs_suite", "nas", pbPoint(1, ms-60_000), pbPoint(2, ms)),
		serie("mirador_sonde_echecs_suite", "box", pbPoint(0, ms)),
		serie("mirador_sonde_echecs_suite", "vide"),
		serie("mirador_sonde_echecs_suite", "nan", pbPoint(math.NaN(), ms)),
		serie("mirador_sonde_succes", "autre", pbPoint(0, ms)))
	for _, token := range []string{tokenPC, tokenCollecteur} {
		if c := b.metriques(token, corps); c != http.StatusNoContent {
			t.Fatalf("envoi : %d", c)
		}
	}
	if attendu := []string{"4 nas 2", "4 box 0"}; !slices.Equal(dit, attendu) {
		t.Errorf("signalé : %q", dit)
	}
}
