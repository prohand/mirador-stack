// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// TestLisibleParTousWindows (CI Windows) : un fichier du dossier temporaire
// de l'utilisateur n'est pas lisible par tous ; il le devient avec une ACE
// « Tout le monde : lecture ».
func TestLisibleParTousWindows(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(chemin, []byte("ci-token-0123456789abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(chemin)
	if lisibleParTous(chemin, info) {
		t.Fatal("fichier temporaire vu lisible par tous")
	}
	if _, err := LireToken(chemin); err != nil {
		t.Fatalf("token refusé : %v", err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:PAI(A;;FA;;;BA)(A;;FR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, _ := sd.DACL()
	if err := windows.SetNamedSecurityInfo(chemin, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if !lisibleParTous(chemin, info) {
		t.Fatal("« Tout le monde : lecture » non vu")
	}
	if _, err := LireToken(chemin); err == nil {
		t.Fatal("token lisible par tous accepté")
	}
}
