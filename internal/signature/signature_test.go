// SPDX-License-Identifier: GPL-3.0-or-later

package signature

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func cleTest(t *testing.T) (*Privee, *Publique, string) {
	t.Helper()
	k, err := NouvellePrivee()
	if err != nil {
		t.Fatal(err)
	}
	ecrite, err := k.Publique()
	if err != nil {
		t.Fatal(err)
	}
	p, err := LirePublique(ecrite)
	if err != nil {
		t.Fatal(err)
	}
	return k, p, ecrite
}

func signer(t *testing.T, k *Privee, m string) *Signatures {
	t.Helper()
	s, err := k.Signer([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Les deux signatures sont exigées : une seule bonne ne suffit jamais.
func TestDeuxSignaturesExigees(t *testing.T) {
	k, p, _ := cleTest(t)
	autre, _, _ := cleTest(t)
	bon, faux := signer(t, k, "message"), signer(t, autre, "message")
	if err := p.Verifier([]byte("message"), bon); err != nil {
		t.Fatalf("bonnes signatures refusées : %v", err)
	}
	for nom, s := range map[string]*Signatures{
		"P-384 seule bonne":  {P384: bon.P384, MLDSA65: faux.MLDSA65},
		"ML-DSA seule bonne": {P384: faux.P384, MLDSA65: bon.MLDSA65},
		"autre clé":          faux,
		"autre message":      signer(t, k, "autre message"),
	} {
		if err := p.Verifier([]byte("message"), s); !errors.Is(err, ErrFausse) {
			t.Errorf("%s : %v", nom, err)
		}
	}
	if err := p.Verifier([]byte("message"), nil); !errors.Is(err, ErrAbsente) {
		t.Errorf("sans signatures : %v", err)
	}
	if err := p.Verifier([]byte("message"), &Signatures{P384: bon.P384}); !errors.Is(err, ErrFichier) {
		t.Errorf("une signature manquante : %v", err)
	}
}

func TestLireFichier(t *testing.T) {
	k, p, _ := cleTest(t)
	brut, _ := json.MarshalIndent(signer(t, k, "m"), "", "  ")
	if len(brut) > TailleMaxFichier {
		t.Fatalf("fichier de %d octets, plus que la limite", len(brut))
	}
	s, err := Lire(append(brut, '\n'))
	if err != nil || p.Verifier([]byte("m"), s) != nil {
		t.Fatalf("relecture : %v", err)
	}
	champ := strings.Replace(string(brut), "{", `{"autre": 1,`, 1)
	for nom, f := range map[string]string{
		"vide": "", "pas du JSON": "non", "champ inconnu": champ, "suite après la fin": string(brut) + "{}",
		"signature manquante": `{"p384":"AAAA"}`, "trop gros": string(brut) + strings.Repeat(" ", TailleMaxFichier),
	} {
		if _, err := Lire([]byte(f)); !errors.Is(err, ErrFichier) {
			t.Errorf("%s : %v", nom, err)
		}
	}
}

func TestCleEcrite(t *testing.T) {
	k, _, ecrite := cleTest(t)
	secret, err := k.Secret()
	if err != nil || len(secret) != TailleSecret {
		t.Fatalf("secret : %d octets, %v", len(secret), err)
	}
	k2, err := LireSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := k2.Publique(); e != ecrite {
		t.Error("clé relue différente")
	}
	if _, err := LireSecret(secret[1:]); err == nil {
		t.Error("secret coupé accepté")
	}
	b, _ := Octets(ecrite)
	b[5] ^= 1 // le point sort de la courbe
	for nom, c := range map[string]string{
		"vide": "", "sans préfixe": strings.TrimPrefix(ecrite, Prefixe), "coupée": ecrite[:200], "Ed25519": base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"point hors courbe": Prefixe + base64.StdEncoding.EncodeToString(b),
	} {
		if _, err := LirePublique(c); !errors.Is(err, ErrCle) {
			t.Errorf("%s : %v", nom, err)
		}
	}
}

func BenchmarkVerifier(b *testing.B) {
	k, _ := NouvellePrivee()
	e, _ := k.Publique()
	s, _ := k.Signer([]byte("m"))
	b.ReportAllocs()
	for b.Loop() {
		p, err := LirePublique(e)
		if err != nil || p.Verifier([]byte("m"), s) != nil {
			b.Fatal(err)
		}
	}
}

func TestAnnonce(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	autre, _, _ := ed25519.GenerateKey(nil)
	_, _, cle := cleTest(t)
	_, _, cle2 := cleTest(t)
	a, err := SignerAnnonce(priv, cle)
	if err != nil {
		t.Fatal(err)
	}
	brut, _ := json.Marshal(a)
	lue, err := LireAnnonce(append(brut, '\n'))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lue.Verifier([]ed25519.PublicKey{autre, pub}); err != nil {
		t.Errorf("bon document refusé : %v", err)
	}
	for nom, f := range map[string]func() error{
		"autre clé":     func() error { _, err := a.Verifier([]ed25519.PublicKey{autre}); return err },
		"aucune clé":    func() error { _, err := a.Verifier(nil); return err },
		"clé remplacée": func() error { _, err := (&Annonce{cle2, a.Signature}).Verifier([]ed25519.PublicKey{pub}); return err },
		"clé invalide":  func() error { _, err := SignerAnnonce(priv, "mirador2:AAAA"); return err },
		"vide":          func() error { _, err := LireAnnonce(nil); return err },
		"champ inconnu": func() error { _, err := LireAnnonce([]byte(`{"cle":"x","autre":1}`)); return err },
		"suite":         func() error { _, err := LireAnnonce(append(brut, brut...)); return err },
	} {
		if f() == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
	// Une signature de manifeste ne vaut pas pour une clé : messages différents.
	if strings.HasPrefix(string(messageAnnonce(cle)), "mirador-agent") {
		t.Error("message d'un manifeste")
	}
}
