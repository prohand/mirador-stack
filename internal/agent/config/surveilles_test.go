// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "testing"

// Chemins à surveiller (SPEC § 511) : acceptés seulement là où rien de
// personnel ne se trouve.
func TestValiderCheminSurveille(t *testing.T) {
	for _, c := range []string{"/etc/nginx", "/etc/nginx/nginx.conf", "/var/www", "/opt", "/srv", "/usr/local/bin", "/var/lib/docker", "/opt/mon appli"} {
		if err := ValiderCheminSurveille(c); err != nil {
			t.Errorf("%s refusé : %v", c, err)
		}
	}
	for _, c := range []string{"", "etc", "/", "/etc/", "/etc2", "/etc/../root", "/etc/*.conf", "/root/.ssh", "/home/a", "/proc/1", "/var/log", "/var", "/usr", "/usr/bin", "/etc/a|b", "/etc/a,b", "/etc/a\nb", `/etc/a"b`} {
		if ValiderCheminSurveille(c) == nil {
			t.Errorf("%q accepté", c)
		}
	}
}
