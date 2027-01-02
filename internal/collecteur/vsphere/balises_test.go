// SPDX-License-Identifier: GPL-3.0-or-later

package vsphere

import (
	"encoding/xml"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
)

// Une balise à des millions d'attributs ne remplit pas la mémoire.
func TestBaliseAuxMillionsDAttributs(t *testing.T) {
	piege := `<a>` + strings.Repeat(`<b c="1"/>`, 30_000) + `<x` + strings.Repeat(` a=">"`, 2_000_000)
	var avant, apres runtime.MemStats
	runtime.ReadMemStats(&avant)
	d := xml.NewDecoder(&balisesCourtes{r: strings.NewReader(piege)})
	var err error
	balises := 0
	for ; err == nil; balises++ {
		_, err = d.Token()
	}
	runtime.ReadMemStats(&apres)
	if !errors.Is(err, errReponse) || errors.Is(err, io.EOF) || balises < 60_000 {
		t.Errorf("%d morceaux lus, erreur %v", balises, err)
	}
	if mo := (apres.TotalAlloc - avant.TotalAlloc) >> 20; mo > 40 {
		t.Errorf("%d Mo demandés en tout", mo)
	}
}
