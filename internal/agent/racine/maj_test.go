// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
	"mirador-stack/internal/version"
)

// Mise à jour de l'assistant root par lui-même (SPEC § 22.5).
func TestMettreAJourAssistant(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, autre, _ := ed25519.GenerateKey(rand.Reader)
	ancienneCle, ancienneVersion, ancienDossier, ancienFormat := majagent.ClesPubliques, version.Version, dossierAssistant, verifierFormat
	t.Cleanup(func() {
		majagent.ClesPubliques, version.Version, dossierAssistant, verifierFormat = ancienneCle, ancienneVersion, ancienDossier, ancienFormat
	})
	verifierFormat = func([]byte) error { return nil } // « binaires » de test : du texte
	majagent.ClesPubliques = base64.StdEncoding.EncodeToString(pub)
	version.Version = "1.0.0"

	racineDir, bin := t.TempDir(), t.TempDir()
	dossierAssistant = racineDir + "/"
	cible := filepath.Join(racineDir, "mirador-agent")
	_ = os.WriteFile(cible, []byte("assistant 1.0.0"), 0o755)
	cfg := config.Agent{MajAuto: true, MajRacine: true, DossierBin: bin}

	poser := func(v string, cle ed25519.PrivateKey, contenu string) {
		t.Helper()
		nom := "mirador-agent-" + v
		h := sha256.Sum256([]byte(contenu))
		m := protocole.Manifeste{Version: v, Architecture: runtime.GOARCH, SHA256: hex.EncodeToString(h[:]), Taille: int64(len(contenu))}
		m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(cle, m.MessageSigne()))
		brut, _ := json.Marshal(m)
		_ = os.Remove(filepath.Join(bin, nom))
		_ = os.WriteFile(filepath.Join(bin, nom), []byte(contenu), 0o755)
		_ = os.WriteFile(filepath.Join(bin, nom+".manifeste.json"), brut, 0o644)
		_ = os.Remove(filepath.Join(bin, "current"))
		_ = os.Symlink(nom, filepath.Join(bin, "current"))
	}
	contenu := func() string { b, _ := os.ReadFile(cible); return string(b) }

	// Rien à faire : réglage local qui l'interdit, ou pas de mise à jour auto.
	poser("1.1.0", priv, "assistant 1.1.0")
	for _, c := range []config.Agent{{MajAuto: true, MajRacine: false, DossierBin: bin}, {MajAuto: false, MajRacine: true, DossierBin: bin}} {
		if msg, err := MettreAJourAssistant(c, cible); msg != "" || err != nil || contenu() != "assistant 1.0.0" {
			t.Fatalf("interdit, mais : %q %v", msg, err)
		}
	}
	// Version encore à l'essai : on attend.
	_ = os.WriteFile(filepath.Join(bin, "essai.json"), []byte("{}"), 0o600)
	if msg, _ := MettreAJourAssistant(cfg, cible); msg != "" {
		t.Fatal("mise à jour pendant l'essai de l'agent")
	}
	_ = os.Remove(filepath.Join(bin, "essai.json"))
	// Hors du dossier de l'assistant : jamais.
	if msg, _ := MettreAJourAssistant(cfg, filepath.Join(t.TempDir(), "x")); msg != "" {
		t.Fatal("remplacement hors du dossier de l'assistant")
	}
	// Signée par une autre clé : refusée.
	poser("1.1.0", autre, "assistant pirate")
	if _, err := MettreAJourAssistant(cfg, cible); err == nil || contenu() != "assistant 1.0.0" {
		t.Fatalf("signature d'une autre clé acceptée : %v", err)
	}
	// Binaire changé après la signature : refusé (empreinte).
	poser("1.1.0", priv, "assistant 1.1.0")
	_ = os.WriteFile(filepath.Join(bin, "mirador-agent-1.1.0"), []byte("assistant 1.1.X"), 0o755)
	if _, err := MettreAJourAssistant(cfg, cible); err == nil || contenu() != "assistant 1.0.0" {
		t.Fatalf("binaire modifié accepté : %v", err)
	}
	// Binaire remplacé par un lien : refusé (lien jamais suivi).
	poser("1.1.0", priv, "assistant 1.1.0")
	_ = os.Remove(filepath.Join(bin, "mirador-agent-1.1.0"))
	_ = os.Symlink("/etc/passwd", filepath.Join(bin, "mirador-agent-1.1.0"))
	if _, err := MettreAJourAssistant(cfg, cible); err == nil || contenu() != "assistant 1.0.0" {
		t.Fatalf("lien suivi : %v", err)
	}
	// Version plus ancienne : jamais (même signée).
	poser("0.9.0", priv, "assistant 0.9.0")
	if msg, err := MettreAJourAssistant(cfg, cible); msg != "" || err != nil || contenu() != "assistant 1.0.0" {
		t.Fatalf("retour arrière : %q %v", msg, err)
	}
	// Nouvelle clé connue de root (SPEC § 578) : Ed25519 seul ne suffit plus,
	// et un fichier de signatures abîmé est refusé.
	k, _ := signature.NouvellePrivee()
	cleDouble, _ := k.Publique()
	ancienne := majagent.ClesPubliques
	majagent.ClesPubliques = ancienne + "," + cleDouble
	poser("1.1.0", priv, "assistant 1.1.0")
	if _, err := MettreAJourAssistant(cfg, cible); !errors.Is(err, signature.ErrAbsente) || contenu() != "assistant 1.0.0" {
		t.Fatalf("Ed25519 seul malgré la nouvelle clé : %v", err)
	}
	fichierS := filepath.Join(bin, "mirador-agent-1.1.0"+signature.Suffixe)
	_ = os.WriteFile(fichierS, []byte("{}"), 0o644)
	if _, err := MettreAJourAssistant(cfg, cible); !errors.Is(err, signature.ErrFichier) || contenu() != "assistant 1.0.0" {
		t.Fatalf("signatures abîmées : %v", err)
	}
	var m protocole.Manifeste
	brutM, _ := os.ReadFile(filepath.Join(bin, "mirador-agent-1.1.0.manifeste.json"))
	_ = json.Unmarshal(brutM, &m)
	sig, _ := k.Signer(m.MessageSigne())
	brutS, _ := json.Marshal(sig)
	_ = os.WriteFile(fichierS, brutS, 0o644)
	if _, err := MettreAJourAssistant(cfg, cible); err != nil || contenu() != "assistant 1.1.0" {
		t.Fatalf("deux signatures refusées : %v", err)
	}
	_ = os.Remove(fichierS)
	_ = os.WriteFile(cible, []byte("assistant 1.0.0"), 0o755)
	majagent.ClesPubliques = ancienne
	// Manifeste absent (bug du 13/11) : rien d'installé, mais signalé.
	poser("1.1.0", priv, "assistant 1.1.0")
	_ = os.Remove(filepath.Join(bin, "mirador-agent-1.1.0.manifeste.json"))
	if _, err := MettreAJourAssistant(cfg, cible); err == nil || !strings.Contains(err.Error(), "manifeste signé absent") || contenu() != "assistant 1.0.0" {
		t.Fatalf("manifeste absent : %v", err)
	}
	// Signée, mais pas un exécutable de ce système (SPEC § 181 (revue du
	// 10/12)) : refusée par le vrai contrôle de format.
	verifierFormat = majagent.VerifierFormat
	poser("1.1.0", priv, "assistant 1.1.0")
	if _, err := MettreAJourAssistant(cfg, cible); !errors.Is(err, majagent.ErrFormat) || contenu() != "assistant 1.0.0" {
		t.Fatalf("binaire d'un autre système accepté : %v", err)
	}
	verifierFormat = func([]byte) error { return nil }
	// Cas normal : signée, confirmée, plus récente → remplacée, ancienne gardée.
	poser("1.1.0", priv, "assistant 1.1.0")
	msg, err := MettreAJourAssistant(cfg, cible)
	if err != nil || !strings.Contains(msg, "1.0.0 → 1.1.0") || contenu() != "assistant 1.1.0" {
		t.Fatalf("mise à jour : %q %v (%q)", msg, err, contenu())
	}
	if b, _ := os.ReadFile(cible + ".precedent"); string(b) != "assistant 1.0.0" {
		t.Error("ancienne version non gardée")
	}
}

// Nouvelle clé de signature (SPEC § 579) : root la prend lui-même dans le
// document gardé par l'agent, une seule fois, jamais sans les deux signatures.
func TestAssistantPrendLaNouvelleCle(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, inconnue, _ := ed25519.GenerateKey(rand.Reader)
	ancienneCle, ancienneVersion, ancienDossier, ancienFormat := majagent.ClesPubliques, version.Version, dossierAssistant, verifierFormat
	t.Cleanup(func() {
		majagent.ClesPubliques, version.Version, dossierAssistant, verifierFormat = ancienneCle, ancienneVersion, ancienDossier, ancienFormat
	})
	verifierFormat = func([]byte) error { return nil }
	majagent.ClesPubliques = base64.StdEncoding.EncodeToString(pub)
	version.Version = "1.1.0" // déjà à la version de l'agent : seule la clé est à prendre
	racineDir, bin := t.TempDir(), t.TempDir()
	dossierAssistant = racineDir + "/"
	cible := filepath.Join(racineDir, "mirador-agent")
	doubles := filepath.Join(racineDir, "cles-publiques-v2.txt")
	cfg := config.Agent{MajAuto: true, MajRacine: true, DossierBin: bin, FichierClesDoubles: doubles}

	k, _ := signature.NouvellePrivee()
	cle, _ := k.Publique()
	man := protocole.Manifeste{Version: "1.1.0", Architecture: runtime.GOARCH, SHA256: strings.Repeat("a", 64), Taille: 3}
	man.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, man.MessageSigne()))
	ecrire := func(nom string, v any) {
		b, _ := json.Marshal(v)
		_ = os.WriteFile(filepath.Join(bin, nom), b, 0o644)
	}
	_ = os.Symlink("mirador-agent-1.1.0", filepath.Join(bin, "current"))
	ecrire("mirador-agent-1.1.0.manifeste.json", man)
	pasPrise := func(quoi string) {
		t.Helper()
		msg, err := MettreAJourAssistant(cfg, cible)
		if _, e := os.Stat(doubles); msg != "" || err != nil || !errors.Is(e, os.ErrNotExist) {
			t.Fatalf("%s : %q %v", quoi, msg, err)
		}
	}
	pasPrise("sans document")
	bonne, _ := signature.SignerAnnonce(priv, cle)
	ecrire(majagent.NomAnnonce, bonne)
	pasPrise("version signée en Ed25519 seul")
	sig, _ := k.Signer(man.MessageSigne())
	ecrire("mirador-agent-1.1.0"+signature.Suffixe, sig)
	fausse, _ := signature.SignerAnnonce(inconnue, cle)
	ecrire(majagent.NomAnnonce, fausse)
	pasPrise("document signé par une clé inconnue")

	ecrire(majagent.NomAnnonce, bonne)
	if msg, err := MettreAJourAssistant(cfg, cible); err != nil || !strings.Contains(msg, majagent.EmpreinteCle(cle)) {
		t.Fatalf("clé pas prise : %q %v", msg, err)
	}
	brut, err := os.ReadFile(doubles)
	if err != nil || !strings.Contains(string(brut), cle) {
		t.Fatalf("fichier root : %v", err)
	}
	if info, _ := os.Stat(doubles); info.Mode().Perm() != 0o644 {
		t.Errorf("droits : %v", info.Mode().Perm())
	}
	// Déjà prise : un autre document signé en Ed25519 ne change plus rien.
	k2, _ := signature.NouvellePrivee()
	cle2, _ := k2.Publique()
	autre, _ := signature.SignerAnnonce(priv, cle2)
	ecrire(majagent.NomAnnonce, autre)
	if msg, err := MettreAJourAssistant(cfg, cible); msg != "" || err != nil {
		t.Errorf("second passage : %q %v", msg, err)
	}
	if b, _ := os.ReadFile(doubles); string(b) != string(brut) {
		t.Error("clé remplacée par un second document")
	}
}
