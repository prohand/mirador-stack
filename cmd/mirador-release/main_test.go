// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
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
	// Script de la CI (SPEC § 580), avec le vrai outil : mêmes fichiers.
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 nécessaire")
	}
	outil := filepath.Join(dir, "outil")
	if s, err := exec.Command("go", "build", "-o", outil, ".").CombinedOutput(); err != nil { // #nosec G204 -- essai local
		t.Fatalf("%v %s", err, s)
	}
	dist := filepath.Join(dir, "dist")
	_ = os.Mkdir(dist, 0o700)
	signe := filepath.Join(dist, filepath.Base(binaire))
	_ = os.WriteFile(signe, contenu, 0o755)
	brutMan, _ := os.ReadFile(man)
	_ = os.WriteFile(signe+".manifeste.json", brutMan, 0o600)
	image := filepath.Join(dist, "mirador-server-image-1.2.3")
	if code, s := faire("signer-image", "-cle", cle, "-version", "1.2.3", "-empreinte", "sha256:"+strings.Repeat("a", 64), "-sortie", image+".manifeste.json"); code != 0 {
		t.Fatal(s)
	}
	brutCle2, _ := os.ReadFile(cle2)
	script := func(env ...string) (string, error) {
		c := exec.Command("bash", "../../.github/signature-double.sh", outil, dist, cle) // #nosec G204 -- script du dépôt
		c.Env = append(os.Environ(), env...)
		s, err := c.CombinedOutput()
		return string(s), err
	}
	if s, err := script(); err != nil || !strings.Contains(s, "Ed25519 seulement") {
		t.Errorf("sans secret : %v %s", err, s)
	}
	if s, err := script("MIRADOR_PHRASE_DOUBLE=" + mot); err == nil {
		t.Errorf("un secret oublié : %s", s)
	}
	// Mauvais fichier collé dans le secret (SPEC § 607) : dit clairement, sans
	// montrer ce qui a été collé.
	brutActuelle, _ := os.ReadFile(cle)
	for nom, colle := range map[string]string{"clé publique": publique + "\n", "clé actuelle": string(brutActuelle), "autre JSON": "[1]", "vide": "  "} {
		s, err := script("MIRADOR_CLE_DOUBLE="+colle, "MIRADOR_PHRASE_DOUBLE="+mot, "MIRADOR_PHRASE="+mot)
		if err == nil || !strings.Contains(s, "::error::Le secret MIRADOR_CLE_DOUBLE ne contient pas la nouvelle clé") || strings.Contains(s, "Traceback") || strings.Contains(s, publique) {
			t.Errorf("%s dans le secret : %v %s", nom, err, s)
		}
	}
	if _, err := os.Stat(signe + signature.Suffixe); err == nil {
		t.Error("signé sans les secrets")
	}
	if s, err := script("MIRADOR_CLE_DOUBLE="+string(brutCle2), "MIRADOR_PHRASE_DOUBLE="+mot, "MIRADOR_PHRASE="+mot); err != nil {
		t.Fatalf("%v %s", err, s)
	}
	if code, s := faire("verifier", "-publique", publique, signe+".manifeste.json", signe); code != 0 {
		t.Error(s)
	}
	var m protocole.Manifeste
	brut, _ = os.ReadFile(image + ".manifeste.json")
	_ = json.Unmarshal(brut, &m)
	brut, _ = os.ReadFile(image + signature.Suffixe)
	if m.Signatures, err = signature.Lire(brut); err != nil {
		t.Fatal(err)
	}
	if _, err := release.VerifierImage(&m, "1.2.3", []string{publique}); err != nil {
		t.Errorf("image : %v", err)
	}
	brut, _ = os.ReadFile(filepath.Join(dist, "mirador-nouvelle-cle.json"))
	if a, err := signature.LireAnnonce(brut); err != nil || majagent.VerifierAnnonce(a, f.Publique) != nil {
		t.Errorf("document joint à la version : %v", err)
	}
}
