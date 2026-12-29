// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"errors"
	"testing"
	"time"
)

// Assistant tué pendant la lecture (serveur « mail », 29/12) : l'essai est déjà
// écrit, et le passage suivant ne recommence pas.
func TestPlaceEssaiPasFini(t *testing.T) {
	jour := time.Date(2026, 12, 29, 14, 0, 0, 0, time.Local)
	arret := errors.New("arrêt")
	r := &Resultat{}
	if err := mesurerPlaces(r, jour, func() error { return arret }); !errors.Is(err, arret) {
		t.Fatal("la lecture ne doit pas commencer si l'essai n'est pas écrit :", err)
	}
	if r.PlaceEssai.IsZero() || r.Place != nil {
		t.Fatalf("essai attendu : %+v", r)
	}
	chemin := t.TempDir() + "/root.json"
	r.Format = FormatAssistant
	if err := Ecrire(chemin, r); err != nil {
		t.Fatal(err)
	}
	lu, err := Lire(chemin)
	if err != nil || !lu.PlaceEssai.Equal(r.PlaceEssai) {
		t.Fatal("essai perdu :", err)
	}
	plein := map[string]place{"/": {100 << 30, 99 << 30}}
	n := 0
	for x := jour.Add(15 * time.Minute); x.Before(jour.Add(24 * time.Hour)); x = x.Add(15 * time.Minute) {
		if placeDue(dernierePlace(lu), "mail", plein, x) {
			if x.Hour() < heurePlace || x.Hour() > 5 {
				t.Errorf("nouvel essai à %s, la nuit attendue", x.Format("15:04"))
			}
			lu.PlaceEssai = x
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d essais en 24 h, un attendu", n)
	}
}
