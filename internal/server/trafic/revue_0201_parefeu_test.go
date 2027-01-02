// SPDX-License-Identifier: GPL-3.0-or-later

package trafic

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// Nombre de pare-feu : juste même s'ils n'ont aucune adresse en commun.
func TestNombreDePareFeu(t *testing.T) {
	b := nouveauBanc(t)
	tok, col := b.machine("collecteur-lan", "collecteur")
	debut := b.now.Add(-5 * time.Minute)
	for _, x := range [][3]string{{"fw-a", "192.168.1.20", "maison"}, {"fw-b", "192.168.2.20", "maison"}, {"fw-c", "192.168.3.20", "bureau"}} {
		b.equipement(x[0], col, x[2])
		if code, msg := b.envoyer(tok, resume(debut, x[0], lan(x[1], 1000, 200))); code != http.StatusNoContent {
			t.Fatal(code, msg)
		}
	}
	b.equipement("muet", col, "maison") // n'a rien envoyé
	for _, x := range []struct {
		fin  time.Time
		site string
		n    int
	}{{b.now, "", 3}, {b.now, "maison", 2}, {b.now, "bureau", 1}, {b.now, "ailleurs", 0}, {b.now.Add(-12 * time.Hour), "", 0}} {
		r, err := b.mag.Lire(context.Background(), x.fin, time.Hour, x.site, 10)
		if err != nil || r.Exportateurs != x.n {
			t.Errorf("%v %q : %d pare-feu, attendu %d (%v)", x.fin, x.site, r.Exportateurs, x.n, err)
		}
	}
}
