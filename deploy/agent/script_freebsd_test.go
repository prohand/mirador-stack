// SPDX-License-Identifier: GPL-3.0-or-later

package installagent

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// TestScriptFreeBSD : le script FreeBSD (SPEC § 175) est du sh POSIX valide
// (FreeBSD n'a pas bash), sans tournure propre à bash, embarqué tel quel,
// et ne met jamais le jeton sur une ligne de commande.
func TestScriptFreeBSD(t *testing.T) {
	disque, err := os.ReadFile("mirador-agent-install-freebsd.sh")
	if err != nil {
		t.Fatal(err)
	}
	if string(disque) != string(ScriptFreeBSD) {
		t.Error("script FreeBSD embarqué différent du fichier")
	}
	s := string(ScriptFreeBSD)
	if !strings.HasPrefix(s, "#!/bin/sh\n") {
		t.Error("le script doit commencer par #!/bin/sh")
	}
	// Tournures de bash absentes du sh de FreeBSD.
	for _, motif := range []string{`\[\[`, `BASH_`, `<<<`, `\$'`, `(?m)^\s*function\s`, `\$\{[A-Za-z_]+//`, `(?m)^\s*declare\s`, `runuser`, `systemctl`, `sha256sum`} {
		if regexp.MustCompile(motif).MatchString(s) {
			t.Errorf("tournure non disponible sous FreeBSD : %s", motif)
		}
	}
	// Jeton et token : dans le fichier de configuration de curl, jamais
	// dans ses arguments (visibles dans « ps »).
	if strings.Contains(s, `-H "Authorization`) || strings.Contains(s, `--header`) {
		t.Error("jeton passé en argument de curl")
	}
	for _, attendu := range []string{"systeme=freebsd", "--proto =https", "install -S -o", "chroot -u", "-K \"$TELE/curl.conf\""} {
		if !strings.Contains(s, attendu) {
			t.Errorf("le script devrait contenir %q", attendu)
		}
	}
	// SPEC § 181 (revue du 10/12) : root ne lance jamais le binaire reçu
	// (non signé) et ne lit jamais un fichier de l'agent lui-même (un lien
	// token -> fichier de root serait suivi) : tout passe par en_agent.
	for _, attendu := range []string{
		`en_agent() { chroot -u "$UTILISATEUR" -g "$UTILISATEUR" / "$@"; }`,
		`en_agent timeout 30 "$BINAIRE_CIBLE" -version`,
		`en_agent "$BINAIRE_CIBLE" -verifier`,
		`en_agent head -c 4096 "$1"`,
		`AUTH=$(secret_agent "$VARDB/token")`,
		`if [ -L "$VARDB" ]`,
	} {
		if !strings.Contains(s, attendu) {
			t.Errorf("garde-fou absent : %s", attendu)
		}
	}
	interdits := []*regexp.Regexp{
		regexp.MustCompile(`"\$BINAIRE_CIBLE" -`), // lancé : seulement par en_agent (contrôlé ci-dessous)
		regexp.MustCompile(`< "\$VARDB/`),
		regexp.MustCompile(`-s "\$VARDB/`),
	}
	for _, l := range lignesCode(s) {
		for i, re := range interdits {
			if re.MatchString(l) && !(i == 0 && strings.Contains(l, "en_agent ")) {
				t.Errorf("tournure dangereuse (%s) : %s", re, strings.TrimSpace(l))
			}
		}
	}
	for _, sh := range []string{"dash", "sh"} {
		if _, err := exec.LookPath(sh); err != nil {
			continue
		}
		if sortie, err := exec.Command(sh, "-n", "mirador-agent-install-freebsd.sh").CombinedOutput(); err != nil { // #nosec G204 -- nom fixe
			t.Fatalf("%s -n : %v\n%s", sh, err, sortie)
		}
		break
	}
}
