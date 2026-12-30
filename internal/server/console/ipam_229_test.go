// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

// IPv6 globale d'une machine du LAN (demande du 16/12, SPEC § 229) :
// « IPv6 globale », pas « IP publique » ; hors du filtre « Publiques » ;
// type du sous-réseau choisi par un administrateur (audité), pas par un
// compte en lecture.
func TestIpamIPv6Globale(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.ipamDonnees(t)
	ts := b.h.maintenant().Unix()
	p6 := netip.MustParsePrefix("2a01:db8:d6f:7842::/64")
	if _, err := b.db.Exec(`INSERT INTO ipam_reseaux(prefixe, debut, fin, nom, site, premiere, derniere) VALUES (?, ?, ?, '', '', ?, ?)`,
		p6.String(), ipamOctets("2a01:db8:d6f:7842::"), ipamOctets("2a01:db8:d6f:7842:ffff:ffff:ffff:ffff"), ts-86400, ts); err != nil {
		t.Fatal(err)
	}
	// pve1 : 192.168.10.1 sur eth0 (ipamDonnees) et une IPv6 globale sur
	// la même interface → LAN.
	if _, err := b.db.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, nom, machine, interface, site, sources, premiere, derniere) VALUES (?, 'aa:bb:cc:00:00:01', '2a01:db8:d6f:7842::3', '', 'pve1', 'eth0', '', 1, ?, ?)`,
		ipamOctets("2a01:db8:d6f:7842::3"), ts-86400, ts); err != nil {
		t.Fatal(err)
	}
	csrf := b.csrf(cl, "/settings/ipam")
	b.cocherIpam(t)
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "agents": {"1"}, "unifi": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})

	ligne := func(corps, ip string) string {
		i := strings.Index(corps, "<code class=\"sans-coupure\">"+string(avecFiches(ip))+"</code>")
		if i < 0 {
			return ""
		}
		j := strings.Index(corps[i:], "</tr>")
		return corps[i : i+j]
	}
	_, corps, _ := b.get(cl, "/ipam/subnet?p=toutes")
	if l := ligne(corps, "2a01:db8:d6f:7842::3"); !strings.Contains(l, "IPv6 globale") || strings.Contains(l, "IP publique") {
		t.Errorf("IPv6 du LAN : %s", l)
	}
	if l := ligne(corps, "203.0.113.5"); !strings.Contains(l, "IP publique") {
		t.Errorf("VPS : %s", l)
	}
	if _, c, _ := b.get(cl, "/ipam/subnet?p=toutes&type=publiques"); strings.Contains(c, "2a01:db8:d6f:7842::3") || !strings.Contains(c, "203.0.113.5") {
		t.Error("filtre Publiques")
	}
	if _, c, _ := b.get(cl, "/ipam/subnet?p=toutes&type=globales"); !strings.Contains(c, "2a01:db8:d6f:7842::3") || strings.Contains(c, "203.0.113.5") {
		t.Error("filtre IPv6 globales du LAN")
	}
	// Carte « Adresses publiques » : le VPS seul ; pastille LAN dans la liste.
	_, c, _ := b.get(cl, "/ipam")
	if !strings.Contains(c, `type=publiques" title="VPS, hébergeurs, accès internet"><div class="kpi-tete">Adresses publiques</div><div class="kpi-valeur">1</div>`) {
		t.Error("carte Adresses publiques : l'IPv6 du LAN comptée")
	}
	if !strings.Contains(c, `<span class="pastille globale">LAN</span>`) {
		t.Error("type LAN absent de la liste des sous-réseaux")
	}

	// Choix à la main : DMZ → « IP publique ». Valeur inconnue refusée.
	_, page, _ := b.get(cl, "/ipam/subnet?p="+url.QueryEscape(p6.String()))
	if !strings.Contains(page, `value="genre"`) || !strings.Contains(page, "Automatique (détecté : LAN)") {
		t.Fatal("formulaire du type absent")
	}
	csrf = trouver(t, reCSRF, page)
	b.post(cl, "/ipam/reseau", url.Values{"csrf": {csrf}, "action": {"genre"}, "prefixe": {p6.String()}, "genre": {"wan"}})
	b.post(cl, "/ipam/reseau", url.Values{"csrf": {csrf}, "action": {"genre"}, "prefixe": {"2a01:db8:d6f:7842::1/64"}, "genre": {"dmz"}})
	// Sous-réseau inconnu de l'IPAM : refusé (SPEC § 230.2).
	b.post(cl, "/ipam/reseau", url.Values{"csrf": {csrf}, "action": {"genre"}, "prefixe": {"198.51.100.0/24"}, "genre": {"dmz"}})
	if b.nbAudit("ipam_reseau_type") != 0 {
		t.Error("valeur ou préfixe faux accepté")
	}
	b.post(cl, "/ipam/reseau", url.Values{"csrf": {csrf}, "action": {"genre"}, "prefixe": {p6.String()}, "genre": {"dmz"}})
	if b.nbAudit("ipam_reseau_type") != 1 {
		t.Fatal("type non enregistré ou non audité")
	}
	_, corps, _ = b.get(cl, "/ipam/subnet?p=toutes")
	if l := ligne(corps, "2a01:db8:d6f:7842::3"); !strings.Contains(l, "IP publique") {
		t.Errorf("DMZ : %s", l)
	}
	// Compte en lecture : pas de formulaire, envoi refusé.
	lea := b.connecterLecture(t)
	_, cl2, _ := b.get(lea, "/ipam/subnet?p="+url.QueryEscape(p6.String()))
	if strings.Contains(cl2, `value="genre"`) || !strings.Contains(cl2, "type : DMZ") {
		t.Error("lecture : formulaire visible ou type absent")
	}
	b.post(lea, "/ipam/reseau", url.Values{"csrf": {trouver(t, reCSRF, cl2)}, "action": {"genre"}, "prefixe": {p6.String()}, "genre": {""}})
	if b.nbAudit("ipam_reseau_type") != 1 {
		t.Error("lecture : changement accepté")
	}
	// Retour en automatique.
	b.post(cl, "/ipam/reseau", url.Values{"csrf": {csrf}, "action": {"genre"}, "prefixe": {p6.String()}, "genre": {""}})
	var n int
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM ipam_genres`).Scan(&n)
	if n != 0 || b.nbAudit("ipam_reseau_type") != 2 {
		t.Errorf("retour en automatique : %d ligne(s)", n)
	}
}
