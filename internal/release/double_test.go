// SPDX-License-Identifier: GPL-3.0-or-later

package release

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"runtime"
	"testing"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
)

func TestCleDoubleChiffree(t *testing.T) {
	f, err := NouvelleCleDouble(phrase)
	if err != nil {
		t.Fatal(err)
	}
	brut, _ := json.Marshal(f)
	k, err := LireCleDouble(brut, phrase)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := k.Publique(); p != f.Publique {
		t.Error("clé publique différente")
	}
	if _, err := LireCleDouble(brut, []byte("mauvaise phrase de passe")); !errors.Is(err, ErrPhrase) {
		t.Errorf("mauvaise phrase : %v", err)
	}
	autre, _ := NouvelleCleDouble(phrase)
	for nom, m := range map[string]func(*FichierCle){
		"clé publique remplacée": func(f *FichierCle) { f.Publique = autre.Publique },
		"chiffré modifié": func(f *FichierCle) {
			b, _ := base64.StdEncoding.DecodeString(f.Chiffre)
			b[0] ^= 1
			f.Chiffre = base64.StdEncoding.EncodeToString(b)
		},
		"format changé": func(f *FichierCle) { f.Format = FormatCle },
	} {
		g := *f
		m(&g)
		b, _ := json.Marshal(&g)
		if _, err := LireCleDouble(b, phrase); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
	// Chaque commande refuse la clé de l'autre.
	if _, err := LireCle(brut, phrase); err == nil {
		t.Error("clé double lue comme une clé Ed25519")
	}
	ancienne, _ := NouvelleCle(phrase)
	b, _ := json.Marshal(ancienne)
	if _, err := LireCleDouble(b, phrase); err == nil {
		t.Error("clé Ed25519 lue comme une clé double")
	}
	if _, err := NouvelleCleDouble([]byte("court")); err == nil {
		t.Error("phrase courte acceptée")
	}
}

func TestSignerDouble(t *testing.T) {
	f, _ := NouvelleCle(phrase)
	brut, _ := json.Marshal(f)
	priv, err := LireCle(brut, phrase)
	if err != nil {
		t.Fatal(err)
	}
	f2, _ := NouvelleCleDouble(phrase)
	brut, _ = json.Marshal(f2)
	k, err := LireCleDouble(brut, phrase)
	if err != nil {
		t.Fatal(err)
	}
	binaire := executable(t)
	m, err := Signer(priv, binaire, protocole.ProduitAgent, "1.2.3", runtime.GOARCH, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := SignerDouble(k, m, []byte("autre binaire")); err == nil || m.Signatures != nil {
		t.Error("autre binaire signé")
	}
	if err := SignerDouble(k, m, nil); err == nil {
		t.Error("signé sans voir le binaire")
	}
	if err := Verifier(m, binaire, f2.Publique); err == nil {
		t.Error("vérifié sans les nouvelles signatures")
	}
	if err := SignerDouble(k, m, binaire); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{f.Publique, f2.Publique, f.Publique + "," + f2.Publique} {
		if err := majagent.VerifierManifeste(m, "1.0.0", p); err != nil {
			t.Errorf("refusé par l'agent : %v", err)
		}
	}
	if err := Verifier(m, binaire, f2.Publique); err != nil {
		t.Error(err)
	}
	// Image du serveur.
	const emp = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mi, err := SignerImage(priv, emp, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	cles := []string{f.Publique, f2.Publique}
	if _, err := VerifierImage(mi, "1.2.3", cles); err == nil {
		t.Error("image acceptée avec Ed25519 seul malgré la nouvelle clé")
	}
	if err := SignerDouble(k, mi, nil); err != nil {
		t.Fatal(err)
	}
	if e, err := VerifierImage(mi, "1.2.3", cles); err != nil || e != emp {
		t.Errorf("image : %q %v", e, err)
	}
}
