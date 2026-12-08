// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

const (
	eVoisins      = `max by (site, adresse, mac) (last_over_time(mirador_voisin_info{interface!~"docker.*|br-.*|veth.*|cni.*|virbr.*|lxcbr.*|podman.*|cali.*|flannel.*"}[15m]))`
	eBaux         = `max by (adresse, mac, nom) (last_over_time(mirador_dhcp_bail_info[35m]))`
	eEtendues     = `max by (reseau, nom, vlan, debut, fin) (last_over_time(mirador_dhcp_etendue_info[35m]))`
	ePing         = `max by (adresse) (last_over_time(mirador_ipam_ping_vu[75m]))`
	eClientsUniFi = `max by (name, alias, ip, mac, site_name) (last_over_time(mirador_unifi_client_info[15m]))`
)

// etape2 : le parc de l'étape 1, plus des voisins, Leazone et le ping.
func etape2() fauxLecteur {
	l := parc()
	l[eVoisins] = []alertes.Echantillon{
		ech("site", "maison", "adresse", "192.168.10.12", "mac", "00:11:32:00:00:8a"), // le nas, déjà connu
		ech("site", "maison", "adresse", "192.168.10.77", "mac", "3c:22:fb:00:00:07"), // téléphone inconnu
		ech("site", "ovh", "adresse", "203.0.113.1", "mac", "00:00:5e:00:01:01"),      // passerelle de l'hébergeur : écartée
		ech("site", "maison", "adresse", "fe80::1", "mac", "3c:22:fb:00:00:07"),       // lien local : écarté
	}
	l[eEtendues] = []alertes.Echantillon{
		ech("reseau", "192.168.10.0/24", "nom", "10 - Maison", "vlan", "10", "debut", "192.168.10.100", "fin", "192.168.10.199"),
		ech("reseau", "192.168.20.0/24", "nom", "20 - Invités", "vlan", "20", "debut", "192.168.20.100", "fin", "192.168.20.250"),
	}
	l[eBaux] = []alertes.Echantillon{
		ech("adresse", "192.168.20.105", "mac", "AA-BB-CC-00-01-05", "nom", "tablette-lea"),
		ech("adresse", "192.168.10.77", "mac", "3c:22:fb:00:00:07", "nom", ""), // bail sans nom
	}
	l[ePing] = []alertes.Echantillon{
		ech("adresse", "192.168.10.12"), // le nas : déjà connu avec sa MAC, pas de doublon
		ech("adresse", "192.168.10.88"), // répond, MAC inconnue
	}
	return l
}

func reglagesEtape2() Reglages {
	r := Defaut()
	r.Actif, r.Ping, r.AlerteInconnu = true, true, true
	return r
}

// Voisins, étendues, baux et ping rangés ; étendue : nom, VLAN, plage.
func TestEtape2Sources(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := reglagesEtape2()
	activer(t, db, reg)
	s := &Suivi{DB: db, Lecteur: etape2()}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	e := LireEtat(ctx, db)
	if e.Voisins != 3 || e.Etendues != 2 || e.Baux != 2 || e.Ping != 2 || e.Erreur != "" {
		t.Errorf("état : %+v", e)
	}
	d, err := Charger(ctx, db, reg, t0)
	if err != nil {
		t.Fatal(err)
	}
	var lan, invites Reseau
	for _, r := range d.Reseaux("") {
		switch r.Prefixe.String() {
		case "192.168.10.0/24":
			lan = r
		case "192.168.20.0/24":
			invites = r
		}
	}
	if lan.Nom != "10 - Maison" || lan.VLAN != 10 || lan.DHCPDebut != "192.168.10.100" || lan.DHCPFin != "192.168.10.199" || lan.Site != "maison" {
		t.Errorf("LAN : %+v", lan)
	}
	if invites.Nom != "20 - Invités" || invites.VLAN != 20 || invites.Utilisees != 1 {
		t.Errorf("invités (étendue sans agent) : %+v", invites)
	}
	adr := map[string][]Adresse{}
	for _, a := range d.adresses {
		adr[a.IP.String()] = append(adr[a.IP.String()], a)
	}
	if n := adr["192.168.10.12"]; len(n) != 1 || n[0].Machine != "nas" || n[0].Sources&(SourceAgent|SourceVoisin|SourcePing) != SourceAgent|SourceVoisin|SourcePing {
		t.Errorf("nas : %+v", n)
	}
	if n := adr["192.168.20.105"]; len(n) != 1 || n[0].Nom != "tablette-lea" || n[0].MAC != "aa:bb:cc:00:01:05" {
		t.Errorf("bail : %+v", n)
	}
	if n := adr["192.168.10.77"]; len(n) != 1 || !n[0].Inconnue() || n[0].Sources&(SourceVoisin|SourceDHCP) != SourceVoisin|SourceDHCP {
		t.Errorf("téléphone : %+v", n)
	}
	if n := adr["192.168.10.88"]; len(n) != 1 || n[0].MAC != "" || n[0].Sources != SourcePing {
		t.Errorf("ping seul : %+v", n)
	}
	if _, ok := adr["203.0.113.1"]; ok {
		t.Error("passerelle publique de l'hébergeur gardée")
	}
	if _, ok := adr["fe80::1"]; ok {
		t.Error("lien local gardé")
	}

	// Leazone injoignable au tour suivant : nom, VLAN et plage gardés.
	l := etape2()
	delete(l, eEtendues)
	s.Lecteur = l
	if err := s.Tour(ctx, t0.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	d, _ = Charger(ctx, db, reg, t0.Add(5*time.Minute))
	for _, r := range d.Reseaux("") {
		if r.Prefixe.String() == "192.168.10.0/24" && (r.Nom != "10 - Maison" || r.VLAN != 10 || r.DHCPDebut == "") {
			t.Errorf("étendue oubliée : %+v", r)
		}
	}
}

// Alerte « appareil inconnu » : après 10 min de présence, une seule fois,
// une note rend l'adresse connue ; rien si l'alerte est coupée.
func TestEtape2AlerteInconnu(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := reglagesEtape2()
	activer(t, db, reg)
	var envois []string
	s := &Suivi{DB: db, Lecteur: etape2(), Langue: func(context.Context) i18n.Langue { return "" },
		Signaler: func(_ context.Context, groupe, texte string) bool {
			envois = append(envois, groupe+"|"+texte)
			return true
		}}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	for i := range 4 { // 0, 5, 10, 15 min
		if err := s.Tour(ctx, t0.Add(time.Duration(i)*5*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if i < 2 && len(envois) != 0 {
			t.Fatalf("tour %d : alerte avant 10 min : %v", i, envois)
		}
	}
	if len(envois) != 1 {
		t.Fatalf("une seule alerte attendue : %v", envois)
	}
	m := envois[0]
	if !strings.HasPrefix(m, "ipam-inconnu|") || !strings.Contains(m, "192.168.10.77 (3c:22:fb:00:00:07)") || !strings.Contains(m, "192.168.10.88") ||
		strings.Contains(m, "192.168.10.12") || strings.Contains(m, "tablette") {
		t.Errorf("message : %s", m)
	}

	// Coupée : rien, même pour une nouvelle adresse.
	reg.AlerteInconnu = false
	activer(t, db, reg)
	l := etape2()
	l[ePing] = append(l[ePing], ech("adresse", "192.168.10.99"))
	s.Lecteur = l
	for i := 4; i < 8; i++ {
		if err := s.Tour(ctx, t0.Add(time.Duration(i)*5*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if len(envois) != 1 {
		t.Fatalf("alerte coupée mais envoyée : %v", envois)
	}
	// Réactivée : les inconnus présents sont marqués, pas de rafale.
	if err := MarquerInconnusSignales(ctx, db, t0.Add(40*time.Minute)); err != nil {
		t.Fatal(err)
	}
	reg.AlerteInconnu = true
	activer(t, db, reg)
	if err := s.Tour(ctx, t0.Add(45*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(envois) != 1 {
		t.Fatalf("rafale à la réactivation : %v", envois)
	}
}

// Scan ping : sous-réseaux vérifiés et bornés.
func TestPrefixesPing(t *testing.T) {
	if ps, err := PrefixesPing([]string{"192.168.10.0/24", " 192.168.20.0/24", "192.168.10.0/24"}); err != nil || len(ps) != 2 {
		t.Errorf("valides : %v %v", ps, err)
	}
	for _, faux := range [][]string{{"192.168.10.1/24"}, {"10.0.0.0/8"}, {"2001:db8::/64"}, {"pas un réseau"},
		{"10.0.0.0/16"}, {"10.0.0.0/20", "10.1.0.0/20"}} { // /16 : trop grand ; 2 × 4 094 > 4 096
		if _, err := PrefixesPing(faux); err == nil {
			t.Errorf("accepté : %v", faux)
		}
	}
	r := Defaut()
	r.Actif = true
	r.VoisinsExclus = []string{"vps1"}
	if !r.VoisinsPour("nas") || r.VoisinsPour("vps1") {
		t.Error("VoisinsPour : exclusion")
	}
	r.Voisins = false
	if r.VoisinsPour("nas") {
		t.Error("VoisinsPour : source décochée")
	}
}

// Client UniFi (SPEC § 163, 0.6.51) : le téléphone vu par ARP, inconnu,
// prend le nom donné par UniFi au tour suivant (même adresse, même MAC).
func TestClientUniFiNomme(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := reglagesEtape2()
	activer(t, db, reg)
	l := etape2()
	s := &Suivi{DB: db, Lecteur: l}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	l[eClientsUniFi] = []alertes.Echantillon{
		ech("name", "iphone-lea", "ip", "192.168.10.77", "mac", "3C:22:FB:00:00:07", "site_name", "maison"),
	}
	if err := s.Tour(ctx, t0.Add(Rythme)); err != nil {
		t.Fatal(err)
	}
	d, err := Charger(ctx, db, reg, t0.Add(Rythme))
	if err != nil {
		t.Fatal(err)
	}
	var vu []Adresse
	for _, a := range d.adresses {
		if a.IP.String() == "192.168.10.77" {
			vu = append(vu, a)
		}
	}
	if len(vu) != 1 || vu[0].Nom != "iphone-lea" || vu[0].Inconnue() || vu[0].Sources&SourceUniFi == 0 {
		t.Errorf("téléphone nommé par UniFi : %+v", vu)
	}
}

const eVLANs = `max by (reseau, nom, vlan) (last_over_time(mirador_dhcp_vlan_info[35m]))`

// VLAN Leazone (SPEC § 166) : sous-réseau trouvé par un agent sans étendue
// → numéro et nom du VLAN ; VLAN sans nom → numéro seul, nom trouvé gardé ;
// étendue → elle passe devant ; VLAN sans agent → nouveau sous-réseau.
func TestVLANsLeazone(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := reglagesEtape2()
	activer(t, db, reg)
	l := etape2()
	l[eVLANs] = []alertes.Echantillon{
		ech("reseau", "192.168.10.0/24", "nom", "Maison (VLAN)", "vlan", "10"), // a une étendue : elle gagne
		ech("reseau", "192.168.40.0/24", "nom", "Caméras", "vlan", "40"),       // pas d'agent : nouveau
		ech("reseau", "192.168.45.0/24", "nom", "", "vlan", "45"),              // sans nom, sans agent
		ech("reseau", "192.168.46.0/24", "nom", "x", "vlan", "9999"),           // VLAN hors bornes : écarté
	}
	s := &Suivi{DB: db, Lecteur: l}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	if e := LireEtat(ctx, db); e.VLANs != 3 || e.Erreur != "" {
		t.Errorf("état : %+v", e)
	}
	d, err := Charger(ctx, db, reg, t0)
	if err != nil {
		t.Fatal(err)
	}
	vus := map[string]Reseau{}
	for _, r := range d.Reseaux("") {
		vus[r.Prefixe.String()] = r
	}
	if r := vus["192.168.10.0/24"]; r.Nom != "10 - Maison" || r.VLAN != 10 || r.DHCPDebut == "" {
		t.Errorf("étendue d'abord : %+v", r)
	}
	if r := vus["192.168.40.0/24"]; r.Nom != "Caméras" || r.VLAN != 40 {
		t.Errorf("VLAN nommé : %+v", r)
	}
	if r := vus["192.168.45.0/24"]; r.Nom != "VLAN 45" || r.VLAN != 45 {
		t.Errorf("VLAN sans nom : %+v", r)
	}
	if _, ok := vus["192.168.46.0/24"]; ok {
		t.Error("VLAN hors bornes gardé")
	}
}

// Sous-réseau d'un agent (nom « eth0 de pve1 ») : le VLAN Leazone donne
// son numéro ; son nom seulement s'il en a un.
func TestAvecVLANs(t *testing.T) {
	p := func(s string) netip.Prefix { return netip.MustParsePrefix(s) }
	reseaux := []reseauTrouve{
		{p: p("192.168.40.0/24"), nom: "vlan40 de dhcp-dns02", site: "maison"},
		{p: p("192.168.45.0/24"), nom: "vlan45 de dhcp-dns02"},
		{p: p("192.168.15.0/24"), nom: "IOT1", etendue: true},
	}
	out := avecVLANs(reseaux, []reseauTrouve{
		{p: p("192.168.40.0/24"), nom: "Caméras", vlan: 40, vlanLeazone: true},
		{p: p("192.168.45.0/24"), vlan: 45, vlanLeazone: true},
		{p: p("192.168.15.0/24"), nom: "autre", vlan: 15, vlanLeazone: true},
	})
	vus := map[string]reseauTrouve{}
	for _, r := range out {
		vus[r.p.String()] = r
	}
	if r := vus["192.168.40.0/24"]; r.nom != "Caméras" || r.vlan != 40 || r.site != "maison" || !r.vlanLeazone {
		t.Errorf("40 : %+v", r)
	}
	if r := vus["192.168.45.0/24"]; r.nom != "vlan45 de dhcp-dns02" || r.vlan != 45 {
		t.Errorf("45 : %+v", r)
	}
	if r := vus["192.168.15.0/24"]; r.nom != "IOT1" || r.vlan != 15 {
		t.Errorf("15 (étendue sans VLAN) : %+v", r)
	}
}
