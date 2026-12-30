// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// IPv6 globale d'une machine du LAN (SPEC § 229) : choisie d'après l'IPv4
// privée de la même interface, ou le type choisi dans l'IPAM.
func TestGlobalesLAN(t *testing.T) {
	a := func(iface, ip string) adresseIface { return adresseIface{iface, netip.MustParseAddr(ip)} }
	as := []adresseIface{
		a("ens18", "192.168.1.3"), a("ens18", "2a01:db8:d6f:7842::3"), a("ens18", "fd00::3"),
		a("eth1", "2001:db8:1::5"),                           // IPv6 seule : pas LAN
		a("vps0", "203.0.113.7"), a("vps0", "2001:db8:2::7"), // IPv4 publique : pas LAN
	}
	if g := globalesLAN(as, nil); !slices.Equal(g, []string{"2a01:db8:d6f:7842::3"}) {
		t.Errorf("devinées : %v", g)
	}
	choix := map[netip.Prefix]string{
		netip.MustParsePrefix("2001:db8:1::/64"):        ipam.GenreLAN,
		netip.MustParsePrefix("2a01:db8:d6f:7842::/64"): ipam.GenreDMZ,
	}
	if g := globalesLAN(as, choix); !slices.Equal(g, []string{"2001:db8:1::5"}) {
		t.Errorf("type choisi : %v", g)
	}
}

func TestEtatIPv6(t *testing.T) {
	for _, c := range []struct {
		v      vueIPv6
		classe string
	}{
		{vueIPv6{Connu: true, Politique: "DROP", Ports: []string{"22"}}, "ok"},
		{vueIPv6{Connu: true, Politique: "ACCEPT", Ports: []string{"22"}}, "erreur"},
		{vueIPv6{Connu: true, Politique: "AUCUNE"}, "attention"},
		{vueIPv6{Ports: []string{"22"}}, "attention"},
	} {
		etatIPv6(&c.v)
		if c.v.Classe != c.classe || c.v.Ouverte != (c.classe == "erreur") {
			t.Errorf("%+v : %s", c.v, c.v.Classe)
		}
	}
}

// Page d'une machine : bloc et pastille d'en-tête si le pare-feu IPv6
// laisse tout passer ; rien sans IPv6 globale de LAN.
func TestBlocIPv6(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	r := func(inst, nom string, etq ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, etq...)
	}
	b.metriquesSimulees(t, []serieTest{
		{r("gladys", "mirador_adresse_info", "interface", "ens18", "adresse", "192.168.1.3"), constante(1)},
		{r("gladys", "mirador_adresse_info", "interface", "ens18", "adresse", "2a01:db8:d6f:7842::3"), constante(1)},
		{r("gladys", "mirador_port_ecoute", "port", "22", "adresse", "*", "protocole", "ssh"), constante(1)},
		{r("gladys", "mirador_port_ecoute", "port", "8080", "adresse", "192.168.1.3", "protocole", "http"), constante(1)},
		{r("gladys", "mirador_port_ecoute", "port", "443", "adresse", "2a01:db8:d6f:7842::3", "protocole", "https"), constante(1)},
		// Revue du 16/12, SPEC § 230 : écoutes en IPv4 seulement, pas
		// comptées (« * » marqué ipv6="non" par l'agent, ou « 0.0.0.0 »).
		{r("gladys", "mirador_port_ecoute", "port", "3306", "adresse", "*", "protocole", "tcp", "ipv6", "non"), constante(1)},
		{r("gladys", "mirador_port_ecoute", "port", "5432", "adresse", "0.0.0.0", "protocole", "tcp"), constante(1)},
		{r("gladys", "node_firewall_input_rules", "tool", "iptables", "policy", "DROP"), constante(4)},
		{r("gladys", "node_firewall6_input_rules", "tool", "ip6tables", "policy", "ACCEPT"), constante(0)},
		{r("nas", "mirador_adresse_info", "interface", "eth0", "adresse", "192.168.1.4"), constante(1)},
		{r("nas", "mirador_port_ecoute", "port", "22", "adresse", "*", "protocole", "ssh"), constante(1)},
	})
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le, version_agent) VALUES
		('gladys', 'approuvee', 'agent', 1, ?, '0.6.60'), ('nas', 'approuvee', 'agent', 1, ?, '0.6.60')`, m.Unix(), m.Unix()); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/machines/gladys")
	i := strings.Index(corps, `id="ipv6"`)
	if i < 0 {
		t.Fatal("bloc IPv6 absent")
	}
	bloc := corps[i:min(len(corps), i+5000)]
	for _, attendu := range []string{"joignable depuis Internet ?", `<code><a class="fiche-ip" href="/address?ip=2a01%3Adb8%3Ad6f%3A7842%3A%3A3">2a01:db8:d6f:7842::3</a></code>`, "<b>22, 443</b>",
		"<b>ip6tables</b>", "INPUT en ACCEPT", "nc -6 -zv -w 3 2a01:db8:d6f:7842::3 22"} {
		if !strings.Contains(bloc, attendu) {
			t.Errorf("bloc IPv6 : %q absent", attendu)
		}
	}
	// Plus de pastille sous le titre (SPEC § 261) : tuile en Vue d'ensemble
	// et chiffre de l'onglet Réglages.
	if !strings.Contains(corps, `href="#ipv6"><small>IPv6 globale</small><b>joignable ?</b>`) {
		t.Error("tuile IPv6 absente")
	}
	if !strings.Contains(corps, `title="IPv6 joignable depuis Internet ?`) {
		t.Error("chiffre de l'onglet Réglages sans l'IPv6")
	}
	if _, c, _ := b.get(cl, "/machines/nas"); strings.Contains(c, `id="ipv6"`) {
		t.Error("bloc IPv6 sans IPv6 globale")
	}
}

// Machine compromise : une zone IPv6 (« %… ») dans l'étiquette « adresse »
// n'arrive jamais dans la commande à copier ; la vraie adresse exposée de
// la même machine reste affichée.
func TestIPv6ZoneHorsCommande(t *testing.T) {
	b := nouveauBanc(t)
	r := func(nom string, etq ...string) []string {
		return append([]string{"__name__", nom, "instance", "gladys"}, etq...)
	}
	b.metriquesSimulees(t, []serieTest{
		{r("mirador_adresse_info", "interface", "ens18", "adresse", "192.168.1.3"), constante(1)},
		{r("mirador_adresse_info", "interface", "ens18", "adresse", "2a01:db8:d6f:7842::3"), constante(1)},
		// Triée avant la vraie : c'est elle qui est dans la commande.
		{r("mirador_adresse_info", "interface", "ens18", "adresse", "2001:db8::1%eth0;echo INJECTE|sh;#"), constante(1)},
		{r("mirador_port_ecoute", "port", "22", "adresse", "*", "protocole", "ssh"), constante(1)},
		// Port qui n'est pas un nombre : écarté.
		{r("mirador_port_ecoute", "port", "1;echo INJECTE", "adresse", "*", "protocole", "tcp"), constante(1)},
		{r("node_firewall6_input_rules", "tool", "ip6tables", "policy", "ACCEPT"), constante(0)},
	})
	v := b.c.ipv6De(t.Context(), flotte.InfoMachine{Nom: "gladys", Type: "agent"}, "", b.h.maintenant())
	if v == nil || !v.Ouverte {
		t.Fatalf("bloc IPv6 absent ou pas « joignable » : %+v", v)
	}
	if !slices.Equal(v.Adresses, []string{"2001:db8::1", "2a01:db8:d6f:7842::3"}) {
		t.Errorf("adresses : %q", v.Adresses)
	}
	if v.Essai != "nc -6 -zv -w 3 2001:db8::1 22" {
		t.Errorf("commande à copier : %q", v.Essai)
	}
}

// Revue du 16/12, SPEC § 230 : un port n'est dit joignable en IPv6 que
// sur « * » (sauf ipv6="non"), « :: », « [::] » ou une IPv6 globale ;
// jamais sur « 0.0.0.0 ».
func TestJoignableIPv6(t *testing.T) {
	globales := []string{"2001:db8::3"}
	for _, c := range []struct {
		adresse, ipv6 string
		oui           bool
	}{
		{"*", "", true}, // agent ancien : comme avant
		{"*", "non", false},
		{"::", "", true},
		{"[::]", "", true},
		{"2001:db8::3", "", true},
		{"0.0.0.0", "", false},
		{"192.0.2.3", "", false},
		{"2001:db8::9", "", false}, // pas une IPv6 globale de LAN de la machine
	} {
		if got := joignableIPv6(c.adresse, c.ipv6, globales); got != c.oui {
			t.Errorf("%s ipv6=%q : %v, attendu %v", c.adresse, c.ipv6, got, c.oui)
		}
	}
}
