// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

// SPEC § 391 : le bloc Paquets nomme le gestionnaire de la machine, même si
// les versions ne le disent pas (système lu par l'agent).
func TestPaquetsSelonLeSysteme(t *testing.T) {
	b := nouveauBanc(t)
	var series []serieTest
	ajouter := func(m, id, like, avant, apres string) {
		series = append(series,
			serieTest{[]string{"__name__", "node_os_info", "instance", m, "id", id, "id_like", like}, constante(1)},
			serieTest{[]string{"__name__", "apt_upgrades_pending", "instance", m}, constante(1)},
			serieTest{[]string{"__name__", "apt_upgrades_security_pending", "instance", m}, constante(0)},
			serieTest{[]string{"__name__", "apt_upgrade_package", "instance", m, "package", "outil", "from", avant, "to", apres, "security", "0"}, constante(1)},
			serieTest{[]string{"__name__", "apt_upgrade_package", "instance", m, "package", "ajoute", "from", "", "to", apres, "security", "0"}, constante(1)})
	}
	ajouter("deb1", "debian", "", "1.0-1", "1.1-1")
	ajouter("rocky1", "rocky", "rhel centos fedora", "1.0-1.el9", "1.1-1.el9")
	ajouter("rocky2", "rocky", "rhel centos fedora", "1.0-1", "1.1-1")
	ajouter("rocky3", "rocky", "", "1.0-1", "1.1-1") // famille absente
	ajouter("fedora1", "fedora", "", "1.0-1", "1.1-1")
	ajouter("suse1", "opensuse-leap", "suse opensuse", "1.0-1", "1.1-1")
	b.metriquesSimulees(t, series)
	b.machinesApprouvees(t, "deb1", "rocky1", "rocky2", "rocky3", "fedora1", "suse1")
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	for m, veut := range map[string][2]string{
		"deb1":    {"« apt-get --simulate dist-upgrade »", "<code>sudo apt update &amp;&amp; sudo apt upgrade</code>"},
		"rocky1":  {"« dnf check-update »", "<code>sudo dnf upgrade</code>"},
		"rocky2":  {"« dnf check-update »", "<code>sudo dnf upgrade</code>"},
		"rocky3":  {"« dnf check-update »", "<code>sudo dnf upgrade</code>"},
		"fedora1": {"« dnf check-update »", "<code>sudo dnf upgrade</code>"},
		"suse1":   {"« zypper list-updates »", "<code>sudo zypper update</code>"},
	} {
		_, page, _ := b.get(cl, "/machines/"+m)
		bloc := blocDetails(page, `id="paquets"`)
		for _, x := range veut {
			if !strings.Contains(bloc, x) {
				t.Errorf("%s : %q absent", m, x)
			}
		}
		if !strings.Contains(bloc, "ajoute") {
			t.Errorf("%s : paquet ajouté absent", m)
		}
		if apt := strings.Contains(bloc, "apt "); apt != (m == "deb1") {
			t.Errorf("%s : apt cité %v", m, apt)
		}
	}
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/"}})
	_, page, _ := b.get(cl, "/machines/rocky1")
	if !strings.Contains(blocDetails(page, `id="paquets"`), "nothing is installed") {
		t.Error("bloc Paquets pas traduit")
	}
}

// SPEC § 392 : chaque onglet a sa traduction (« Rapports » et « Connexions » oubliés).
func TestOngletsTraduits(t *testing.T) {
	for _, o := range append(slices.Clone(ongletsMail), ongletsCyber...) {
		if !i18n.Connu(o.Nom) {
			t.Errorf("onglet « %s » pas traduit", o.Nom)
		}
	}
}

func TestResteCertificat(t *testing.T) {
	for d, veut := range map[time.Duration]string{62 * 24 * time.Hour: "62 j", 49 * time.Hour: "2 j", 30 * time.Hour: "30 h",
		40 * time.Minute: "40 min", -time.Hour: "0 min"} {
		if s := resteCertificat(d); s != veut {
			t.Errorf("%s : %q, attendu %q", d, s, veut)
		}
	}
}
