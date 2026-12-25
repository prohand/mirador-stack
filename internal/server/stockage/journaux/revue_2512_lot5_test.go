// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// N° 71 : assez de lignes lues d'un coup pour dépasser la limite, plus rien
// après : « tronqué » est dit quand même.
func TestRevue2512Tronque(t *testing.T) {
	h := nouvelleHorloge(t0.Add(time.Minute))
	m := ouvrir(t, t.TempDir(), h, 0)
	defer m.Fermer()
	for i := 0; i < 600; i++ {
		if err := m.Ecrire(ctx, []stockage.Ligne{ligne(time.Duration(i)*time.Millisecond, "pc", "info", "x")}); err != nil {
			t.Fatal(err)
		}
	}
	debut, fin := periode(time.Minute)
	for limite, tronque := range map[int]bool{500: true, 599: true, 600: false, 700: false} {
		r, err := m.Chercher(ctx, Requete{Debut: debut, Fin: fin, Limite: limite}, lim)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Lignes) != min(limite, 600) || r.Tronque != tronque {
			t.Errorf("limite %d : %d lignes, tronqué %v (attendu %v)", limite, len(r.Lignes), r.Tronque, tronque)
		}
	}
}
