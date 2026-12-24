// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"bytes"
	"net/http/httptest"
	"testing"
)

func TestEnvoyerBinaire(t *testing.T) {
	for _, n := range []int{0, 1, morceauBinaire, 2*morceauBinaire + 7} {
		b := bytes.Repeat([]byte{7}, n)
		w := httptest.NewRecorder()
		if err := envoyerBinaire(w, bytes.NewReader(b)); err != nil || !bytes.Equal(w.Body.Bytes(), b) {
			t.Errorf("%d octets : %d reçus, %v", n, w.Body.Len(), err)
		}
	}
}
