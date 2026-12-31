// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/release"
	"mirador-stack/internal/signature"
)

func phraseFixe(p string) lirePhrase {
	return func(string) ([]byte, error) { return []byte(p), nil }
}

func TestParcoursComplet(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("binaire ELF requis")
	}
	dir := t.TempDir()
	cle := filepath.Join(dir, "cle.json")
	var so, se bytes.Buffer
	if code := lancer([]string{"cle", "-sortie", cle}, &so, &se, phraseFixe("phrase de passe de test")); code != 0 {
		t.Fatalf("cle : %s", se.String())
	}
	if info, _ := os.Stat(cle); info.Mode().Perm() != 0o600 {
		t.Errorf("droits du fichier de clé : %v", info.Mode().Perm())
	}
	// Jamais d'écrasement.
	if code := lancer([]string{"cle", "-sortie", cle}, &so, &se, phraseFixe("phrase de passe de test")); code == 0 {
		t.Fatal("clé écrasée")
	}
	var f release.FichierCle
	brut, _ := os.ReadFile(cle)
	_ = json.Unmarshal(brut, &f)
	if !strings.Contains(so.String(), f.Publique) {
		t.Error("clé publique non affichée")
	}

	exe, _ := os.Executable()
	binaire := filepath.Join(dir, "mirador-agent-linux-"+runtime.GOARCH)
	contenu, _ := os.ReadFile(exe)
	_ = os.WriteFile(binaire, contenu, 0o755)
	if code := lancer([]string{"signer", "-cle", cle, "-version", "1.2.3", "-arch", runtime.GOARCH, binaire}, &so, &se, phraseFixe("mauvaise phrase !!")); code == 0 {
		t.Fatal("signé avec une mauvaise phrase")
	}
	se.Reset()
	if code := lancer([]string{"signer", "-cle", cle, "-version", "1.2.3", "-arch", runtime.GOARCH, binaire}, &so, &se, phraseFixe("phrase de passe de test")); code != 0 {
		t.Fatalf("signer : %s", se.String())
	}
	so.Reset()
	if code := lancer([]string{"verifier", "-publique", f.Publique, binaire + ".manifeste.json", binaire}, &so, &se, nil); code != 0 || !strings.Contains(so.String(), "OK") {
		t.Fatalf("verifier : %s %s", so.String(), se.String())
	}
	// Phrases différentes à la création.
	n := 0
	alterne := func(string) ([]byte, error) { n++; return []byte(strings.Repeat("x", 12+n)), nil }
	if code := lancer([]string{"cle", "-sortie", filepath.Join(dir, "autre.json")}, &so, &se, alterne); code == 0 {
		t.Error("phrases différentes acceptées")
	}
}

// Nouvelle clé (SPEC § 578) : création, signature d'un manifeste déjà fait,
// vérification.
func TestParcoursCleDouble(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("binaire ELF requis")
	}
	dir := t.TempDir()
	cle, cle2 := filepath.Join(dir, "cle.json"), filepath.Join(dir, "double.json")
	const mot = "phrase de passe de test"
	faire := func(args ...string) (int, string) {
		t.Helper()
		var so, se bytes.Buffer
		code := lancer(args, &so, &se, phraseFixe(mot))
		return code, so.String() + se.String()
	}
	for _, a := range [][]string{{"cle", "-sortie", cle}, {"cle-double", "-sortie", cle2}} {
		if code, s := faire(a...); code != 0 {
			t.Fatalf("%v : %s", a, s)
		}
	}
	if info, _ := os.Stat(cle2); info.Mode().Perm() != 0o600 {
		t.Errorf("droits du fichier de clé : %v", info.Mode().Perm())
	}
	if code, _ := faire("cle-double", "-sortie", cle2); code == 0 {
		t.Fatal("clé écrasée")
	}
	pub, err := os.ReadFile(filepath.Join(dir, "double.publique.txt"))
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	contenu, _ := os.ReadFile(exe)
	binaire := filepath.Join(dir, "mirador-agent-linux-"+runtime.GOARCH)
	_ = os.WriteFile(binaire, contenu, 0o755)
	man := binaire + ".manifeste.json"
	if code, s := faire("signer", "-cle", cle, "-version", "1.2.3", "-arch", runtime.GOARCH, binaire); code != 0 {
		t.Fatal(s)
	}
	publique := strings.TrimSpace(string(pub))
	if code, _ := faire("verifier", "-publique", publique, man, binaire); code == 0 {
		t.Error("vérifié sans fichier de signatures")
	}
	for nom, a := range map[string][]string{"ancienne clé": {"-cle", cle, man, binaire}, "sans binaire": {"-cle", cle2, man}, "pas un manifeste": {"-cle", cle2, binaire, binaire}} {
		if code, _ := faire(append([]string{"signer-double"}, a...)...); code == 0 {
			t.Errorf("%s : signé", nom)
		}
	}
	if code, s := faire("signer-double", "-cle", cle2, man, binaire); code != 0 {
		t.Fatal(s)
	}
	doc := filepath.Join(dir, "annonce.json")
	if code, _ := faire("annoncer-cle", "-cle", cle2, "-sortie", doc, filepath.Join(dir, "double.publique.txt")); code == 0 {
		t.Error("nouvelle clé annoncée par elle-même")
	}
	if code, s := faire("annoncer-cle", "-cle", cle, "-sortie", doc, filepath.Join(dir, "double.publique.txt")); code != 0 {
		t.Fatal(s)
	}
	var f release.FichierCle
	brut, _ := os.ReadFile(cle)
	_ = json.Unmarshal(brut, &f)
	brut, _ = os.ReadFile(doc)
	if a, err := signature.LireAnnonce(brut); err != nil || majagent.VerifierAnnonce(a, f.Publique) != nil || a.Cle != publique {
		t.Errorf("document refusé par le serveur : %v", err)
	}
	if code, s := faire("verifier", "-publique", publique, man, binaire); code != 0 || !strings.Contains(s, "OK") {
		t.Fatal(s)
	}
}
