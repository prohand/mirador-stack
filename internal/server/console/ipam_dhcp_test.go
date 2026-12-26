// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/ipam"
)

// Serveurs DHCP qui répondent (SPEC § 409) : inconnu d'abord, « C'est le
// mien » le confirme pour ce collecteur seulement, Leazone reconnu seul.
func TestIpamDHCP(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "c1", "c2", "srv")
	if _, err := b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom IN ('c1', 'c2')`); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(cl, "/settings/ipam")
	b.cocherIpam(t)
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "agents": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	csrf = b.csrf(cl, "/ipam")
	if _, corps, _ := b.get(cl, "/ipam"); !strings.Contains(corps, "<code>--dhcp</code>") {
		t.Error("sans recherche : dire comment l'activer")
	}
	vu := func(col, ip string) serieTest {
		return serieTest{[]string{"__name__", "mirador_dhcp_serveur_vu", "instance", col, "collecteur", col, "serveur", ip, "interface", "eth0",
			"passerelle", ip, "dns", ""}, constante(1)}
	}
	le := constante(float64(b.h.maintenant().Unix()))
	b.metriquesSimulees(t, []serieTest{vu("c1", "192.168.1.1"), vu("c1", "192.168.1.2"),
		{[]string{"__name__", "mirador_dhcp_serveur_leazone", "instance", "dhcp1", "collecteur", "c1", "serveur", "192.168.1.2"}, constante(1)},
		{[]string{"__name__", "mirador_dhcp_recherche_timestamp_seconds", "instance", "c1", "collecteur", "c1"}, le},
		{[]string{"__name__", "mirador_dhcp_recherche_timestamp_seconds", "instance", "c2", "collecteur", "c2"}, le},
		{[]string{"__name__", "mirador_dhcp_recherche_echec", "instance", "c2", "collecteur", "c2", "interface", "eth0", "motif", "port"}, constante(1)},
	})
	page := func() string { t.Helper(); _, corps, _ := b.get(cl, "/ipam"); return corps }
	pageContient(t, page(), []string{"1 inconnu", "C'est le mien", "Adresse de votre serveur Leazone", "192.168.1.1 distribue des adresses, vu par c1",
		"eth0 : le port 68 est tenu par un autre programme"}, []string{"<code>--dhcp</code>"})
	poster := func(col, ip, action string) string {
		t.Helper()
		_, corps, _ := b.post(cl, "/ipam/dhcp", url.Values{"csrf": {csrf}, "collecteur": {col}, "serveur": {ip}, "action": {action}})
		return corps
	}
	poster("c1", "192.168.1.1", "connu")
	poster("srv", "192.168.1.1", "connu") // pas un collecteur
	poster("c2", "<b>", "connu")
	l, err := ipam.LireDHCPConnus(context.Background(), b.db)
	if err != nil || len(l) != 1 || l[0].Collecteur != "c1" || l[0].Serveur != "192.168.1.1" || b.nbAudit("ipam_dhcp_connu") != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	pageContient(t, page(), []string{"confirmé", "Ne plus confirmer"}, []string{"1 inconnu", "distribue des adresses, vu"})
	poster("c1", "192.168.1.1", "oublier")
	if l, _ := ipam.LireDHCPConnus(context.Background(), b.db); len(l) != 0 || b.nbAudit("ipam_dhcp_oublie") != 1 {
		t.Errorf("%+v", l)
	}
}
