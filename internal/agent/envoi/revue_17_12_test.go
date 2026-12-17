// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Revue du 17/12 : une erreur de lecture passagère (trop de fichiers
// ouverts) ne supprime plus le lot du disque : il est gardé et relu plus
// tard. Un lot vide ou disparu est retiré et compté dans « jetés ».
func TestDebordLecturePassagere(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "metriques")
	d, err := OuvrirDebord(dir, 1000, 100)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFile(100) // 1 lot de 100 en mémoire
	f.AvecDisque(d)
	for _, c := range []byte("abc") { // a, b sur disque ; c en mémoire
		f.Ajouter(lotDe(c, 100))
	}
	// Plus de descripteurs de fichiers : les lots du disque restent.
	d.lire = func(string) ([]byte, error) { return nil, &os.PathError{Op: "open", Err: syscall.EMFILE} }
	if l := f.Premier(); l == nil || l[0] != 'c' {
		t.Fatalf("pendant l'erreur : %q (attendu le lot en mémoire)", l)
	}
	if l := f.Dernier(); l == nil || l[0] != 'c' {
		t.Fatalf("pendant l'erreur, Dernier : %q", l)
	}
	if _, _, jetes := f.Etat(); f.LotsDisque() != 2 || jetes != 0 {
		t.Fatalf("lots du disque supprimés : %d sur disque, %d jetés", f.LotsDisque(), jetes)
	}
	// L'erreur passe : les lots du disque partent, dans l'ordre.
	d.lire = nil
	if l := f.Premier(); l == nil || l[0] != 'a' {
		t.Fatalf("après l'erreur : %q", l)
	}
	// Lot vide (abîmé) ou disparu : retiré et compté.
	if err := os.WriteFile(d.chemin(d.fichiers[0].num), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(d.chemin(d.fichiers[1].num)); err != nil {
		t.Fatal(err)
	}
	if l := f.Premier(); l == nil || l[0] != 'c' {
		t.Fatalf("lots abîmés : %q", l)
	}
	if _, _, jetes := f.Etat(); f.LotsDisque() != 0 || jetes != 2 {
		t.Errorf("lots abîmés : %d sur disque, %d jetés (attendu 0, 2)", f.LotsDisque(), jetes)
	}
}

// Revue du 17/12 : Sauver rend le nombre de lots qu'il n'a pas pu écrire
// sur disque (ils étaient perdus sans être comptés).
func TestSauverEchecCompte(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "metriques")
	d, err := OuvrirDebord(dir, 1000, 100)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFile(1000)
	f.AvecDisque(d)
	f.Ajouter(lotDe('x', 50))
	f.Ajouter(lotDe('y', 50))
	if err := os.RemoveAll(dir); err != nil { // écriture impossible
		t.Fatal(err)
	}
	if n := f.Sauver(); n != 2 {
		t.Errorf("Sauver : %d lots non écrits, attendu 2", n)
	}
	if lots, _, _ := f.Etat(); lots != 0 {
		t.Errorf("%d lots encore en mémoire", lots)
	}
	// Écriture réussie : 0.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.Ajouter(lotDe('z', 50))
	if n := f.Sauver(); n != 0 || f.LotsDisque() != 1 {
		t.Errorf("Sauver : %d non écrits, %d sur disque", n, f.LotsDisque())
	}
	// Sans tampon disque : rien n'est retiré (compté par Etat), 0.
	g := NewFile(1000)
	g.Ajouter(lotDe('w', 50))
	n := g.Sauver()
	if lots, _, _ := g.Etat(); n != 0 || lots != 1 {
		t.Errorf("sans tampon disque : Sauver %d, %d lots en mémoire (attendu 0, 1)", n, lots)
	}
}
