// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package majagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/signature"
)

func cleDouble(t *testing.T) (string, *signature.Privee) {
	t.Helper()
	k, err := signature.NouvellePrivee()
	if err != nil {
		t.Fatal(err)
	}
	p, err := k.Publique()
	if err != nil {
		t.Fatal(err)
	}
	return p, k
}

// Clé double (SPEC § 578) : connue, elle exige ses deux signatures et Ed25519
// ne suffit plus ; inconnue, rien ne change.
func TestCleDouble(t *testing.T) {
	pub, priv := cleTest(t)
	pub2, k := cleDouble(t)
	pub3, k3 := cleDouble(t)
	bin := []byte("binaire de test")

	m := manifeste(priv, "1.2.0", bin, false)
	if err := VerifierManifeste(m, "1.1.0", pub+","+pub2); !errors.Is(err, ErrSignature) || !errors.Is(err, signature.ErrAbsente) {
		t.Errorf("Ed25519 seul accepté malgré la nouvelle clé : %v", err)
	}
	m.Signatures, _ = k.Signer(m.MessageSigne())
	for nom, cles := range map[string]string{"les deux clés": pub + "," + pub2, "nouvelle clé seule": pub2, "ancienne clé seule": pub, "clé suivante": pub3 + "," + pub2} {
		if err := VerifierManifeste(m, "1.1.0", cles); err != nil {
			t.Errorf("%s : %v", nom, err)
		}
	}
	if err := VerifierManifeste(m, "1.3.0", pub2); !errors.Is(err, ErrRetourArriere) {
		t.Errorf("retour arrière : %v", err)
	}
	m.Signatures, _ = k3.Signer(m.MessageSigne())
	if err := VerifierManifeste(m, "1.1.0", pub+","+pub2); !errors.Is(err, signature.ErrFausse) {
		t.Errorf("autre clé double acceptée : %v", err)
	}
	// Les signatures ne sont jamais écrites dans le manifeste : une version
	// d'avant refuserait tout.
	brut, _ := json.Marshal(m)
	if strings.Contains(strings.ToLower(string(brut)), "signatures") {
		t.Errorf("signatures dans le manifeste : %s", brut)
	}
}

func TestFichierClesDoubles(t *testing.T) {
	ancien, ancienProp := ClesPubliques, proprietaireCles
	defer func() { ClesPubliques, proprietaireCles = ancien, ancienProp }()
	ClesPubliques = ""
	proprietaireCles = uint32(os.Getuid())
	dir := t.TempDir()
	chemin, chemin2 := filepath.Join(dir, "cles-publiques.txt"), filepath.Join(dir, "cles-publiques-v2.txt")
	if c, err := ClesInstallees(chemin, chemin2); err != nil || c != "" {
		t.Fatalf("fichiers absents : %q %v", c, err)
	}
	ecrire := func(c, s string) {
		if err := os.WriteFile(c, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := clePubTest(t)
	d1, _ := cleDouble(t)
	d2, _ := cleDouble(t)
	d3, _ := cleDouble(t)
	ecrire(chemin, a+"\n")
	ecrire(chemin2, "# actuelle et suivante\n"+d1+"\n"+d2+"\n")
	if c, err := ClesInstallees(chemin, chemin2); err != nil || c != a+","+d1+","+d2 {
		t.Fatalf("clés : %d caractères, %v", len(c), err)
	}
	// Fichier abîmé : erreur, jamais un retour silencieux à Ed25519 seul.
	for nom, s := range map[string]string{"clé coupée": d1[:500], "trois clés": d1 + "\n" + d2 + "\n" + d3, "Ed25519": a, "trop gros": strings.Repeat("#", 17<<10)} {
		ecrire(chemin2, s)
		if _, err := ClesInstallees(chemin, chemin2); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
	ecrire(chemin2, d1)
	_ = os.Chmod(chemin2, 0o666)
	if _, err := ClesInstallees(chemin, chemin2); !errors.Is(err, ErrDroitsCles) {
		t.Errorf("modifiable par tous : %v", err)
	}
	// Une clé double ne va pas dans l'ancien fichier, ni dans l'interface.
	if _, err := ValiderCles(d1); err == nil {
		t.Error("clé double acceptée dans l'ancien fichier")
	}
	if EmpreinteCle(d1) == "" || EmpreinteCle(d1) == EmpreinteCle(d2) {
		t.Error("empreinte d'une clé double")
	}
}

// Les signatures restent à côté du binaire, pour l'assistant root.
func TestInstallerGardeLesSignatures(t *testing.T) {
	dir := t.TempDir()
	_, priv := cleTest(t)
	_, k := cleDouble(t)
	inst := NewInstallateur(dir, "/inutile")
	inst.SelfTest = func(context.Context, string) error { return nil }
	bin := []byte("nouveau binaire")
	m := manifeste(priv, "1.2.0", bin, false)
	m.Signatures, _ = k.Signer(m.MessageSigne())
	if err := inst.Installer(t.Context(), m, bin); err != nil {
		t.Fatal(err)
	}
	if err := inst.Confirmer(); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "mirador-agent-1.2.0"+signature.Suffixe)
	brut, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := signature.Lire(brut); err != nil || *s != *m.Signatures {
		t.Fatalf("signatures gardées : %v", err)
	}
	// Même version réinstallée sans elles : les anciennes ne restent pas.
	m.Signatures = nil
	if err := inst.Installer(t.Context(), m, bin); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("anciennes signatures gardées : %v", err)
	}
}
