// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// Mémoire d'une recherche bornée en octets (SPEC § 305) : les lignes les plus
// récentes sont gardées, et c'est dit.
func TestChercherOctets(t *testing.T) {
	h := nouvelleHorloge(t0)
	m := ouvrir(t, t.TempDir(), h, 256<<10)
	defer m.Fermer()
	const nb, taille = 300, 10_000
	for i := 0; i < nb; i++ {
		if err := m.Ecrire(ctx, []stockage.Ligne{ligne(time.Duration(i)*time.Second, "pc", "info", strings.Repeat("x", taille))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	debut, fin := periode(time.Hour)
	chercher := func(octets, limite int) Resultat {
		t.Helper()
		lim := LimitesRechercheDefaut()
		lim.MaxOctets = octets
		res, err := m.Chercher(ctx, Requete{Debut: debut, Fin: fin, Limite: limite}, lim)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := chercher(1<<20, 1000)
	total := 0
	for i := range res.Lignes {
		total += octetsLigne(&res.Lignes[i])
	}
	if total > 1<<20 || len(res.Lignes) < 95 || !res.Tronque || !res.TropLourd {
		t.Errorf("%d lignes, %d octets, tronqué %v, trop lourd %v", len(res.Lignes), total, res.Tronque, res.TropLourd)
	}
	for i, l := range res.Lignes { // les plus récentes, sans trou
		if want := t0.Add(time.Duration(nb-1-i) * time.Second).UnixMilli(); l.T != want {
			t.Fatalf("ligne %d : heure %d, attendu %d", i, l.T, want)
		}
	}
	if res.BlocsLus >= chercher(0, 1000).BlocsLus {
		t.Error("limite atteinte : la recherche a continué")
	}
	// Limite pas atteinte, ou pas de limite : rien ne change.
	for _, octets := range []int{0, 64 << 20} {
		if res := chercher(octets, 1000); len(res.Lignes) != nb || res.Tronque || res.TropLourd {
			t.Errorf("limite %d : %d lignes, tronqué %v", octets, len(res.Lignes), res.Tronque)
		}
	}
	if res := chercher(64<<20, 50); len(res.Lignes) != 50 || !res.Tronque || res.TropLourd {
		t.Errorf("limite en lignes : %d, tronqué %v, trop lourd %v", len(res.Lignes), res.Tronque, res.TropLourd)
	}
	// Une ligne plus grosse que la limite : rendue quand même.
	if res := chercher(100, 1000); len(res.Lignes) != 1 || !res.TropLourd {
		t.Errorf("une ligne attendue : %d", len(res.Lignes))
	}
}

// Blocs qui se recouvrent : une ligne plus ancienne que celles retirées ne
// revient pas (le résultat n'a pas de trou).
func TestGarderOctetsSansTrou(t *testing.T) {
	l := func(s int, taille int) stockage.Ligne {
		return stockage.Ligne{T: int64(s), Msg: strings.Repeat("x", taille)}
	}
	res := Resultat{Lignes: []stockage.Ligne{l(9, 100), l(8, 100), l(7, 5000), l(6, 100)}}
	if !garderOctets(&res, 2000) || len(res.Lignes) != 2 {
		t.Fatalf("%d lignes", len(res.Lignes))
	}
	res.Lignes = append(res.Lignes, l(5, 10), l(10, 10))
	garderOctets(&res, 2000)
	if len(res.Lignes) != 3 {
		t.Fatalf("%d lignes, attendu 3", len(res.Lignes))
	}
	for _, x := range res.Lignes {
		if x.T < 8 {
			t.Errorf("ligne %d revenue", x.T)
		}
	}
}
