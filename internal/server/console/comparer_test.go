// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
)

// SPEC § 499 : différences marquées, listes, réglages sans secret, noms
// refusés.
func TestComparerMachines(t *testing.T) {
	b, serie := bancMesures(t, "web1", "web2", "web3")
	b.executer(t, `UPDATE machines SET type = 'agent', version_agent = '0.46.0', site = 'paris' WHERE nom IN ('web1', 'web2')`)
	b.executer(t, `UPDATE machines SET type = 'agent', version_agent = '0.45.0', site = 'lyon' WHERE nom = 'web3'`)
	for m, noyau := range map[string]string{"web1": "6.8.0-1", "web2": "6.8.0-2", "web3": "6.8.0-1"} {
		serie(1, "__name__", "node_uname_info", "instance", m, "sysname", "Linux", "release", noyau, "machine", "x86_64")
		serie(1, "__name__", "node_os_info", "instance", m, "pretty_name", "Debian 13")
		serie(1, "__name__", "node_systemd_unit_enabled_active", "instance", m, "name", "nginx.service")
		serie(1, "__name__", "mirador_port_ecoute", "instance", m, "port", "443", "adresse", "*")
	}
	serie(1, "__name__", "node_systemd_unit_enabled_active", "instance", "web2", "name", "redis.service")
	serie(1, "__name__", "mirador_port_ecoute", "instance", "web2", "port", "6379", "adresse", "*")
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le) SELECT 'config_agent:machine:' || id, '{"intervalle":"15s","masquage_perso":["mot-prive"]}', 1 FROM machines WHERE nom = 'web2'`)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { _, s, _ := b.get(c, u); return strings.ReplaceAll(s, "<wbr>", "") }

	pageContient(t, page("/compare?a=web1&b=web2"), []string{"6.8.0-1", "6.8.0-2", "redis.service", "tcp/6379", "<code>intervalle</code>", `class="differe"`},
		[]string{"mot-prive", "aucune différence", "incomplète", "nginx.service"})
	pageContient(t, page("/compare?a=web1&b=web3"), []string{"Les mêmes", "0.45.0", "lyon"}, []string{"intervalle"})
	pageContient(t, page("/compare?a=web1&b=web1"), []string{"deux machines différentes"}, nil)
	pageContient(t, page("/compare?a=web1&b=inconnue"), []string{"Machine inconnue"}, []string{"6.8.0-1"})
	pageContient(t, page("/compare"), []string{"devraient être pareilles"}, []string{"Machine inconnue"})
	pageContient(t, page("/machines/web1"), []string{`href="/compare?a=web1"`}, nil)

}

// Compte limité à un groupe : ni les autres machines, ni ports, ni réglages.
func TestComparerCompteLimite(t *testing.T) {
	b, serie := bancMesures(t, "web1", "web2", "db1")
	b.executer(t, `UPDATE machines SET type = 'agent', version_agent = '0.46.0', site = 'lyon', groupe = CASE nom WHEN 'db1' THEN 'bdd' ELSE 'web' END`)
	serie(1, "__name__", "node_uname_info", "instance", "web1", "sysname", "Linux", "release", "6.8.0-1", "machine", "x86_64")
	serie(1, "__name__", "node_os_info", "instance", "web1", "pretty_name", "Debian 13")
	serie(1, "__name__", "mirador_port_ecoute", "instance", "web2", "port", "6379", "adresse", "*")
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le) SELECT 'config_agent:machine:' || id, '{"intervalle":"15s"}', 1 FROM machines WHERE nom = 'web2'`)
	lea := b.compteLimite()
	code, s, _ := b.get(lea, "/compare?a=web1&b=web2")
	if code != 200 {
		t.Fatal(code)
	}
	pageContient(t, strings.ReplaceAll(s, "<wbr>", ""), []string{"6.8.0-1"}, []string{"db1", "tcp/6379", "<code>intervalle", `href="/inventory"`, "data-ferme>échanger"})
	_, s, _ = b.get(lea, "/compare?a=web1&b=db1")
	pageContient(t, s, []string{"Machine inconnue"}, []string{"6.8.0-1"})
}
