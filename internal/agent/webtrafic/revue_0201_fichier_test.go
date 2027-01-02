// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// suiviEssai : un journal déjà ouvert par le suivi, et le compte des lignes.
func suiviEssai(t *testing.T) (s *suiviFichier, lire func() error, lignes *[]string) {
	t.Helper()
	s = &suiviFichier{chemin: filepath.Join(t.TempDir(), "access.log")}
	t.Cleanup(s.fermer)
	ajouterAuJournal(t, s.chemin, "passé\n")
	lignes = &[]string{}
	lire = func() error { return s.lire(func(l string) { *lignes = append(*lignes, l) }) }
	if err := lire(); err != nil || len(*lignes) != 0 {
		t.Fatal(err, *lignes)
	}
	return s, lire, lignes
}

func ajouterAuJournal(t *testing.T, chemin, texte string) {
	t.Helper()
	f, err := os.OpenFile(chemin, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(texte); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

// Rotation avec plus de 4 Mio en retard : l'ancien journal est lu en entier.
func TestJournalTourneAvecDuRetard(t *testing.T) {
	s, lire, lignes := suiviEssai(t)
	const n = 100_000
	ajouterAuJournal(t, s.chemin, strings.Repeat(strings.Repeat("x", 99)+"\n", n)) // 10 Mo
	if err := os.Rename(s.chemin, s.chemin+".1"); err != nil {
		t.Fatal(err)
	}
	ajouterAuJournal(t, s.chemin, "nouveau\n")
	for range 4 {
		if err := lire(); err != nil {
			t.Fatal(err)
		}
	}
	if len(*lignes) != n+1 || (*lignes)[len(*lignes)-1] != "nouveau" {
		t.Errorf("%d lignes lues, attendu %d", len(*lignes), n+1)
	}
}
