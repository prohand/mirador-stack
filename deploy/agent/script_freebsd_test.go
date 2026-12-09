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
