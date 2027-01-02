// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"strings"
	"testing"
)

// Réglage de sshd séparé par une tabulation : le chemin garde ses majuscules.
func TestReglageSSHDTabulation(t *testing.T) {
	for _, sep := range []string{" ", "\t", "\t\t", " \t", " = ", "=", "\t=\t"} {
		r := t.TempDir()
		poser(t, r, map[string]string{
			"/etc/ssh/sshd_config":       "Include" + sep + "/etc/ssh/Reglages.d/*.conf\n\tAuthorizedKeysFile" + sep + "/etc/ssh/Cles/a=b/%u\t.ssh/Autres\n",
			"/etc/ssh/Reglages.d/a.conf": "PermitRootLogin" + sep + "YES\n",
		})
		c := lireSSHD(r)
		if c.reglages["root"] != "yes" {
			t.Errorf("%q : fichier inclus pas lu : %v", sep, c.reglages)
		}
		if strings.Join(c.motifs, " ") != "/etc/ssh/Cles/a=b/%u .ssh/Autres" {
			t.Errorf("%q : fichiers de clés %q", sep, c.motifs)
		}
	}
}
