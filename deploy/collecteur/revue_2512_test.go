// SPDX-License-Identifier: GPL-3.0-or-later

package installcollecteur

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
)

// script2512 : copie du script dans un dossier de test, sans son contrôle
// « root », avec la configuration en place « ancien ».
func script2512(t *testing.T, ancien string) (script, dossier string) {
	t.Helper()
	for _, outil := range []string{"bash", "runuser"} {
		if _, err := exec.LookPath(outil); err != nil {
			t.Skip(outil + " absent")
		}
	}
	d := t.TempDir()
	s := string(Script)
	for _, r := range [][2]string{
		{"\nETC=/etc/mirador-collector\n", "\nETC=" + d + "/etc\n"},
		{"\nVARLIB=/var/lib/mirador-collector\n", "\nVARLIB=" + d + "/var\n"},
		{`[ "$(id -u)" -eq 0 ] ||`, "true ||"},
	} {
		if !strings.Contains(s, r[0]) {
			t.Fatalf("%q absent du script", r[0])
		}
		s = strings.ReplaceAll(s, r[0], r[1])
	}
	if err := os.MkdirAll(filepath.Join(d, "etc"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "etc", "collector.conf"), []byte(ancien), 0o600); err != nil {
		t.Fatal(err)
	}
	return s, d
}

const ancien2512 = "MIRADOR_NOM=collecteur-1\nMIRADOR_SERVEUR=https://ancien.exemple\nMIRADOR_MAJ_AUTO=non\n" +
	"MIRADOR_SONDES=non\nMIRADOR_TOKEN=secret-a-ne-pas-reprendre\nMIRADOR_URL_LOGS=https://ancien.exemple/logs\n"

// N° 6 : relancer le script effaçait MIRADOR_SONDES=non (refus local des
// sondes demandées par le serveur).
func TestRevue2512ReglagesGardes(t *testing.T) {
	s, d := script2512(t, ancien2512)
	script := filepath.Join(d, "script.sh")
	if err := os.WriteFile(script, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	sortie, err := exec.Command("bash", script, "--langue", "fr", "--afficher-config", "--serveur", "https://mirador.exemple").CombinedOutput() // #nosec G204 -- script du dépôt
	if err != nil {
		t.Fatalf("%v\n%s", err, sortie)
	}
	if strings.Count(string(sortie), "\nMIRADOR_SONDES=non\n") != 1 {
		t.Errorf("MIRADOR_SONDES=non perdu :\n%s", sortie)
	}
	for _, l := range []string{"ne-pas-reprendre", "ancien.exemple"} {
		if strings.Contains(string(sortie), l) {
			t.Errorf("%s repris à tort", l)
		}
	}
	// Accepté par le collecteur.
	_, conf, _ := strings.Cut(string(sortie), "collector.conf\n")
	conf, _, _ = strings.Cut(conf, "\n-----")
	if _, err := config.LireDepuis(strings.NewReader(conf), config.DefautCollecteur()); err != nil {
		t.Errorf("configuration refusée : %v\n%s", err, conf)
	}
}

// N° 6 : un réglage inconnu de la version installée est retiré et cité ; une
// configuration refusée ne remplace jamais celle en place.
func TestRevue2512ConfigurationVerifieeAvant(t *testing.T) {
	for _, c := range []struct {
		ancien string
		refus  bool
	}{
		{ancien2512 + "MIRADOR_CLE_FUTURE=x\n", false},
		{ancien2512 + "MIRADOR_REFUS=x\n", true},
	} {
		s, d := script2512(t, c.ancien)
		i := strings.Index(s, "# config_collecteur :")
		j := strings.Index(s, "unite_collecteur() {")
		k := strings.Index(s, "while :; do\n  config_collecteur")
		l := strings.Index(s, "# ---------------------------------------------------------------- unités systemd\ninfo \"Unités")
		if i < 0 || j < i || k < j || l < k {
			t.Fatalf("morceaux du script introuvables : %d %d %d %d", i, j, k, l)
		}
		code := `set -euo pipefail
ETC=$1/etc; VARLIB=$1/var; BIN_DIR=$1/bin; UTILISATEUR=root; ESSAI=x; VERSION=1; NOM=n; SERVEUR=https://mirador.exemple; CA=; PROXY_SORTANT=; MAJ_AUTO=non
m() { printf '%s' "$1"; }
die() { echo "ERREUR : $1"; exit 1; }
info() { echo "==> $1"; }
chown() { :; }
sous_compte() {
  if grep -q '^MIRADOR_CLE_FUTURE=' "$4"; then echo 'ligne 9 : clé inconnue "MIRADOR_CLE_FUTURE"'; return 1; fi
  if grep -q '^MIRADOR_REFUS=' "$4"; then echo 'refus'; return 1; fi
}
` + s[i:j] + s[k:l]
		sortie, err := exec.Command("bash", "-c", code, "test", d).CombinedOutput() // #nosec G204 -- code du dépôt
		conf, _ := os.ReadFile(filepath.Join(d, "etc", "collector.conf"))
		if c.refus {
			if err == nil || string(conf) != c.ancien {
				t.Errorf("refus : %v, configuration en place changée :\n%s\n%s", err, sortie, conf)
			}
			continue
		}
		if err != nil || !strings.Contains(string(conf), "\nMIRADOR_SONDES=non\n") || strings.Contains(string(conf), "FUTURE") ||
			!strings.Contains(string(sortie), "ATTENTION : MIRADOR_CLE_FUTURE") || !strings.Contains(string(sortie), "repris : MIRADOR_SONDES=non") {
			t.Errorf("clé inconnue : %v\n%s\n%s", err, sortie, conf)
		}
	}
}
