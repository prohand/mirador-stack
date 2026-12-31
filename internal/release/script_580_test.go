// SPDX-License-Identifier: GPL-3.0-or-later

package release

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mirador-stack/internal/signature"
)

// Nouvelle clé dans le script de mirador-maj-serveur (SPEC § 580) : annoncée
// par la clé actuelle, signatures vérifiées, puis ajoutée aux réglages.
func TestScriptMajServeurNouvelleCle(t *testing.T) {
	opensslRawin(t)
	fonctions := fonctionVerifier(t)
	f, _ := NouvelleCle(phrase)
	brutCle, _ := json.Marshal(f)
	priv, err := LireCle(brutCle, phrase)
	if err != nil {
		t.Fatal(err)
	}
	autre, _ := NouvelleCle(phrase)
	k, _ := signature.NouvellePrivee()
	k2, _ := signature.NouvellePrivee()
	double, _ := k.Publique()
	double2, _ := k2.Publique()

	dir := t.TempDir()
	ecrire := func(nom string, v any) string { // comme mirador-release : JSON indenté
		b, _ := json.MarshalIndent(v, "", "  ")
		c := filepath.Join(dir, nom)
		if err := os.WriteFile(c, append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return c
	}
	binaire := executable(t)
	bin := filepath.Join(dir, "binaire")
	_ = os.WriteFile(bin, binaire, 0o600)
	m, err := Signer(priv, binaire, ProduitMajServeur, "1.2.3", runtime.GOARCH, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := SignerDouble(k, m, binaire); err != nil {
		t.Fatal(err)
	}
	sig := ecrire("bon.signatures.json", m.Signatures)
	annonce, _ := signature.SignerAnnonce(priv, double)
	doc := ecrire("nouvelle-cle.json", annonce)

	lancer := func(commande string, args ...string) (string, error) {
		sortie, err := exec.Command("sh", append([]string{"-c", "set -eu\n" + fonctions + "\n" + commande, "essai"}, args...)...).Output() // #nosec G204 -- script du dépôt, essai local
		return strings.TrimSpace(string(sortie)), err
	}
	if g, err := lancer(`cle_annoncee "$1" "$2"`, doc, f.Publique); err != nil || g != double {
		t.Errorf("clé annoncée : %v %.60q", err, g)
	}
	if g, err := lancer(`cle_annoncee "$1" "$2"`, doc, autre.Publique); err != nil || g != "" {
		t.Errorf("document signé par une autre clé : %v %.60q", err, g)
	}
	verifier := `verifier_double "$1" "$2" "$3" mirador-maj-serveur "$4" ` + runtime.GOARCH
	if _, err := lancer(verifier, bin, sig, double, "1.2.3"); err != nil {
		t.Errorf("bonnes signatures refusées : %v", err)
	}
	for nom, a := range map[string][]string{
		"autre clé":     {bin, sig, double2, "1.2.3"},
		"autre version": {bin, sig, double, "1.2.4"},
		"autre binaire": {sig, sig, double, "1.2.3"},
		"sans fichier":  {bin, filepath.Join(dir, "absent"), double, "1.2.3"},
		"pas une clé":   {bin, sig, f.Publique, "1.2.3"},
	} {
		if _, err := lancer(verifier, a...); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}

	conf := filepath.Join(dir, "service.conf")
	_ = os.WriteFile(conf, []byte("# réglages\nDOSSIER_COMPOSE=/opt/mirador\nCLES_PUBLIQUES="+f.Publique+"\nDEPOT=moi/mirador\n"), 0o600)
	if _, err := lancer(`ajouter_cle "$1" "$2"`, conf, double); err != nil {
		t.Fatal(err)
	}
	brut, _ := os.ReadFile(conf)
	if attendu := "# réglages\nDOSSIER_COMPOSE=/opt/mirador\nCLES_PUBLIQUES=" + f.Publique + "," + double + "\nDEPOT=moi/mirador\n"; string(brut) != attendu {
		t.Errorf("réglages : %s", brut)
	}
}
