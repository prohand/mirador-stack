// SPDX-License-Identifier: GPL-3.0-or-later

package installagent

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
)

// Nouvelle signature dans les scripts (SPEC § 580) : mêmes règles que l'agent.
// La clé double connue est exigée, Ed25519 seul ne suffit plus, et un document
// n'est cru que s'il est signé par la clé actuelle.
func TestVerifierNouvelleSignature(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil || !opensslRecent() {
		t.Skip("bash et openssl 3 nécessaires")
	}
	brutAlgos, _ := exec.Command("openssl", "list", "-public-key-algorithms").Output()
	mldsa := strings.Contains(strings.ToUpper(string(brutAlgos)), "ML-DSA-65")
	t.Logf("ML-DSA vérifiée par cet openssl : %v", mldsa)

	pub, priv, _ := ed25519.GenerateKey(nil)
	_, privAutre, _ := ed25519.GenerateKey(nil)
	cle := base64.StdEncoding.EncodeToString(pub)
	k, _ := signature.NouvellePrivee()
	k2, _ := signature.NouvellePrivee()
	double, _ := k.Publique()
	double2, _ := k2.Publique()

	dir := t.TempDir()
	binaire := []byte("un binaire d'essai")
	cheminBinaire := filepath.Join(dir, "binaire")
	_ = os.WriteFile(cheminBinaire, binaire, 0o600)
	h := sha256.Sum256(binaire)
	m := protocole.Manifeste{Version: "1.2.3", Architecture: "amd64", SHA256: hex.EncodeToString(h[:]), Taille: int64(len(binaire))}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.MessageSigne()))
	brut, _ := json.Marshal(m)
	entetes := filepath.Join(dir, "entetes")
	_ = os.WriteFile(entetes, []byte("X-Mirador-Manifeste: "+base64.StdEncoding.EncodeToString(brut)+"\r\n"), 0o600)

	annonce := func(p ed25519.PrivateKey, c string) *signature.Annonce {
		a, err := signature.SignerAnnonce(p, c)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	texte := func(v any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	s, _ := k.Signer(m.MessageSigne())
	autreMessage, _ := k.Signer([]byte("autre chose"))
	rep := func(s *signature.Signatures, a *signature.Annonce) string {
		return texte(protocole.ReponseSignatures{Signatures: s, NouvelleCle: a})
	}
	bonne := annonce(priv, double)
	fichier := func(nom, contenu string) string {
		c := filepath.Join(dir, nom)
		_ = os.WriteFile(c, []byte(contenu), 0o600)
		return c
	}
	pose := fichier("pose", "# commentaire\n"+double+"\n")
	poseAutre := fichier("pose-autre", double2+"\n")
	abime := fichier("abime", "mirador2:AAAA\n")

	code := "set -euo pipefail\nexec 3>&1\ndie() { echo \"refus : $1\" >&3; exit 0; }\nm() { echo \"$1\"; }\n"
	code += ligneScript(t, "openssl_mldsa() {") + "\n"
	for _, nom := range fonctionsSignature {
		code += fonctionScript(t, nom) + "\n"
	}
	code += `verifier_manifeste "$1" "$2" mirador-agent amd64 "$3" "$4" "$5" "$6" >/dev/null; echo "ok $CLE_DOUBLE"`
	const refus = "refus : SIGNATURE INVALIDE : cette machine connaît la nouvelle clé"
	cas := []struct{ nom, supplement, garde, fichier, attendu string }{
		{"Ed25519 seul, comme avant", "", "", "", "ok "},
		{"signatures sans document", rep(s, nil), "", "", "ok "},
		{"document et signatures : clé prise", rep(s, bonne), "", "", "ok " + double},
		{"document pas signé par la clé actuelle", rep(s, annonce(privAutre, double)), "", "", "ok "},
		{"document arrivé trop tôt", rep(s, annonce(priv, double2)), "", "", "ok "},
		{"clé posée par root", rep(s, nil), "", pose, "ok "},
		{"clé posée, signatures cachées", "", "", pose, refus},
		{"clé posée, autre signature", rep(autreMessage, nil), "", pose, refus},
		{"autre clé posée, document ignoré", rep(s, bonne), "", poseAutre, refus},
		{"fichier de clés abîmé", rep(s, bonne), "", abime, "refus : fichier de clés abîmé"},
		{"document gardé", rep(s, nil), texte(bonne), "", "ok " + double},
		{"document gardé, signatures cachées", "", texte(bonne), "", refus},
		{"document gardé abîmé", "", "{", "", "refus : nouvelle clé de signature gardée"},
		{"document gardé abîmé, réparé par le serveur", rep(s, bonne), "{", "", "ok " + double},
	}
	p384Seule := *s
	p384Seule.MLDSA65 = autreMessage.MLDSA65
	if mldsa {
		cas = append(cas, struct{ nom, supplement, garde, fichier, attendu string }{"P-384 bonne, ML-DSA fausse", rep(&p384Seule, nil), "", pose, refus})
	}
	for _, c := range cas {
		sortie, err := exec.Command("bash", "-c", code, "essai", entetes, cheminBinaire, cle, c.supplement, c.garde, c.fichier).CombinedOutput() // #nosec G204 -- code du dépôt, fichiers de test
		if g := strings.TrimSuffix(string(sortie), "\n"); err != nil || (strings.HasPrefix(c.attendu, "ok") && g != c.attendu) || !strings.HasPrefix(g, c.attendu) {
			t.Errorf("%s : %v %.200q, attendu %.80q", c.nom, err, g, c.attendu)
		}
	}
}

// ligneScript : fonction écrite sur une seule ligne du script.
func ligneScript(t *testing.T, debut string) string {
	t.Helper()
	for _, l := range strings.Split(string(Script), "\n") {
		if strings.HasPrefix(l, debut) {
			return l
		}
	}
	t.Fatalf("%q introuvable", debut)
	return ""
}
