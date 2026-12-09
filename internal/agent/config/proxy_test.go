// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"testing"
)

// MIRADOR_PROXY (SPEC § 174) : formes acceptées et refusées.
func TestLireProxy(t *testing.T) {
	for _, c := range []struct {
		v      string
		ok     bool
		direct bool
		hote   string
	}{
		{"", true, false, ""},
		{"direct", true, true, ""},
		{"NONE", true, true, ""},
		{"http://proxy.lan:3128", true, false, "proxy.lan:3128"},
		{"http://proxy.lan:3128/", true, false, "proxy.lan:3128"},
		{"https://proxy.lan:443", true, false, "proxy.lan:443"},
		{"socks5://[fd00::1]:1080", true, false, "[fd00::1]:1080"},
		{"http://agent:p%40ss@proxy.lan:8080", true, false, "proxy.lan:8080"},
		{"proxy.lan:3128", false, false, ""},
		{"http://proxy.lan", false, false, ""},
		{"ftp://proxy.lan:21", false, false, ""},
		{"http://proxy.lan:99999", false, false, ""},
		{"http://proxy.lan:3128/chemin", false, false, ""},
		{"http://proxy.lan:3128?x=1", false, false, ""},
		{"http://proxy.lan:3128\nMIRADOR_MAJ_AUTO=oui", false, false, ""},
	} {
		u, direct, err := LireProxy(c.v)
		if (err == nil) != c.ok || direct != c.direct {
			t.Errorf("%q : err %v, direct %v", c.v, err, direct)
			continue
		}
		if c.hote != "" && (u == nil || u.Host != c.hote) {
			t.Errorf("%q : hôte %v", c.v, u)
		}
	}
	// Clé du fichier local, vérifiée au démarrage.
	a, err := Lire(strings.NewReader("MIRADOR_NOM=web-01\nMIRADOR_SITE=s\nMIRADOR_ENV=e\nMIRADOR_URL_METRIQUES=https://x.example/api/v1/write\nMIRADOR_FICHIER_TOKEN=/etc/t\nMIRADOR_PROXY=http://proxy.lan:3128\n"))
	if err != nil || a.Proxy != "http://proxy.lan:3128" {
		t.Fatalf("MIRADOR_PROXY : %v %q", err, a.Proxy)
	}
	if _, err := Lire(strings.NewReader("MIRADOR_NOM=web-01\nMIRADOR_SITE=s\nMIRADOR_ENV=e\nMIRADOR_URL_METRIQUES=https://x.example/api/v1/write\nMIRADOR_FICHIER_TOKEN=/etc/t\nMIRADOR_PROXY=proxy.lan\n")); err == nil || !strings.Contains(err.Error(), "MIRADOR_PROXY") {
		t.Fatalf("proxy invalide accepté : %v", err)
	}
}
