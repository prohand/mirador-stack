// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package journal

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// inodeEssai : numéro d'inode (Linux et FreeBSD, comme inodeFichier).
func inodeEssai(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino) // #nosec G115 -- numéro d'inode
	}
	return 0
}

// Revue du 16/12, SPEC § 230.3 : rotation par newsyslog (fichier renommé,
// nouveau fichier créé). Les lignes écrites dans l'ancien fichier depuis
// le dernier passage, même après le renommage (syslogd pas encore
// prévenu), sont lues avant le nouveau fichier ; aucune n'est perdue.
func TestRotationSansLignePerdue(t *testing.T) {
	dossier := t.TempDir()
	chemin := filepath.Join(dossier, "messages")
	ajouter := func(nom, texte string) {
		f, err := os.OpenFile(nom, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(texte)
		_ = f.Close()
	}
	s := suiviFichier{chemin: chemin}
	defer s.fermer()
	passer := func(depuisFin bool) string {
		t.Helper()
		lignes, err := s.passer(inodeEssai, depuisFin)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range lignes {
			out = append(out, string(l))
		}
		return strings.Join(out, ",")
	}
	ajouter(chemin, "ancienne\n")
	if l := passer(true); l != "" {
		t.Fatalf("départ : %q", l)
	}
	ajouter(chemin, "a\nb\n")
	if l := passer(false); l != "a,b" {
		t.Fatalf("ajout : %q", l)
	}
	// Rotation entre deux passages : une ligne avant le renommage, une
	// après (syslogd écrit encore dans l'ancien), puis le nouveau fichier.
	ajouter(chemin, "c\n")
	if err := os.Rename(chemin, chemin+".0"); err != nil {
		t.Fatal(err)
	}
	ajouter(chemin+".0", "d\n")
	ajouter(chemin, "e\n")
	if l := passer(false); l != "c,d" {
		t.Fatalf("fin de l'ancien fichier : %q (attendu c,d)", l)
	}
	if l := passer(false); l != "e" {
		t.Fatalf("nouveau fichier : %q (attendu e)", l)
	}
	// L'ancien fichier (compressé puis effacé par newsyslog) n'est plus lu.
	_ = os.Remove(chemin + ".0")
	ajouter(chemin, "f\n")
	if l := passer(false); l != "f" {
		t.Fatalf("après la rotation : %q", l)
	}
	// Position reprise sans fichier ouvert (redémarrage) : rien de relu.
	s2 := suiviFichier{chemin: chemin}
	defer s2.fermer()
	if !s2.reprendre(s.curseur()) {
		t.Fatal("position illisible")
	}
	ajouter(chemin, "g\n")
	if l, _ := s2.passer(inodeEssai, false); len(l) != 1 || string(l[0]) != "g" {
		t.Fatalf("reprise : %q", l)
	}
}
