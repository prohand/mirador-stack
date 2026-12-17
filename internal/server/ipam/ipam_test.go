// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

// fauxLecteur : réponses figées par expression (modifiables entre deux tours).
type fauxLecteur map[string][]alertes.Echantillon

func (f fauxLecteur) Instant(_ context.Context, expr string, _ time.Time) ([]alertes.Echantillon, error) {
	return f[expr], nil
}

func ech(kv ...string) alertes.Echantillon {
	return alertes.Echantillon{Etiquettes: labels.FromStrings(kv...), Valeur: 1}
}

const (
	eAgents = `max by (instance, site, interface, adresse, prefixe, mac) (last_over_time(mirador_adresse_info{interface!~"` + interfacesVirtuelles + `"}[15m]))`
	eUniFi  = `max by (name, ip, mac, site_name) (last_over_time(unpoller_device_info[15m]))`
)

func ouvrir(t testing.TB) *sql.DB {
	t.Helper()
	d := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(context.Background(), db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	return db
}

func activer(t testing.TB, db *sql.DB, r Reglages) {
	t.Helper()
	b, _ := json.Marshal(r)
	if _, err := db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?, ?, 0)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, Cle, string(b)); err != nil {
		t.Fatal(err)
	}
}

func agent(inst, site, iface, ip, prefixe, mac string) alertes.Echantillon {
	return ech("instance", inst, "site", site, "interface", iface, "adresse", ip, "prefixe", prefixe, "mac", mac)
}

// parc : un LAN privé avec deux agents, un VPS public seul, un appareil
// UniFi, une IPv6 de LAN.
func parc() fauxLecteur {
	return fauxLecteur{
		eAgents: {
			agent("pve1", "maison", "vmbr0", "192.168.10.10", "24", "a8:a1:59:00:00:3e"),
			agent("pve1", "maison", "vmbr0", "2a01:db8:12:3450::10", "64", "a8:a1:59:00:00:3e"),
			agent("nas", "maison", "eth0", "192.168.10.12", "24", "00:11:32:00:00:8a"),
			agent("web", "ovh", "eth0", "203.0.113.50", "24", "fa:16:3e:00:00:01"), // public, seul : pas de sous-réseau
			agent("vieux", "maison", "eth0", "192.168.10.30", "", ""),              // agent pas à jour
		},
		eUniFi: {ech("name", "usg-maison", "ip", "192.168.10.1", "mac", "74:83:C2:00:00:01", "site_name", "maison")},
	}
}

func TestTourSousReseauxEtAdresses(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := Defaut()
	reg.Actif = true
	activer(t, db, reg)
	s := &Suivi{DB: db, Lecteur: parc()}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	d, err := Charger(ctx, db, reg, t0)
	if err != nil {
		t.Fatal(err)
	}
	var noms []string
	for _, r := range d.Reseaux("") {
		noms = append(noms, fmt.Sprintf("%s %s %d/%d", r.Prefixe, r.Nom, r.Utilisees, r.Taille))
	}
	// LAN IPv4 (4 adresses dont la passerelle UniFi et l'agent ancien),
	// IPv6 du LAN ; pas le réseau de l'hébergeur du VPS.
	if want := "192.168.10.0/24  4/254|2a01:db8:12:3450::/64  1/-1"; strings.Join(noms, "|") != want {
		t.Errorf("sous-réseaux :\n %s\nattendu\n %s", strings.Join(noms, "|"), want)
	}
	lan := d.Reseaux("maison")[0]
	if lan.PremieresLibres != "192.168.10.2 à .9" {
		t.Errorf("premières libres : %q", lan.PremieresLibres)
	}
	// Adresse publique d'un VPS : à part (retour du 08/12), pas « hors
	// sous-réseau ».
	if hors := d.HorsReseau(); len(hors) != 0 {
		t.Errorf("hors sous-réseau (privées) : %+v", hors)
	}
	pub := d.Publiques()
	if len(pub) != 1 || pub[0].IP.String() != "203.0.113.50" || pub[0].Machine != "web" {
		t.Errorf("adresses publiques : %+v", pub)
	}
	r := d.Resume()
	if r.Reseaux != 2 || r.ReseauxIPv4 != 1 || r.Vues != 6 || r.Conflits != 0 || r.Inconnues != 0 {
		t.Errorf("résumé : %+v", r)
	}
	if e := LireEtat(ctx, db); e.Agents != 4 || e.AvecMAC != 3 || e.UniFi != 1 || e.Adresses != 6 || e.Erreur != "" {
		t.Errorf("état : %+v", e)
	}
	// La passerelle UniFi : nom et MAC en minuscules.
	det, err := LireDetail(ctx, db, reg, netip.MustParsePrefix("192.168.10.0/24"), t0)
	if err != nil || len(det.Adresses) != 4 || det.Adresses[0].Nom != "usg-maison" || det.Adresses[0].MAC != "74:83:c2:00:00:01" {
		t.Fatalf("détail : %+v %v", det.Adresses, err)
	}
	if _, err := LireDetail(ctx, db, reg, netip.MustParsePrefix("10.0.0.0/8"), t0); err != ErrInconnu {
		t.Errorf("sous-réseau absent : %v", err)
	}
}

// L'agent ancien est mis à jour : sa ligne sans MAC disparaît (pas de
// doublon). Deux MAC vues en même temps pour une adresse : conflit. Un
// appareil qui change d'adresse : signalé.
func TestConflitEtChangement(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := Defaut()
	reg.Actif = true
	activer(t, db, reg)
	l := parc()
	s := &Suivi{DB: db, Lecteur: l}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	l[eAgents] = []alertes.Echantillon{
		agent("vieux", "maison", "eth0", "192.168.10.30", "24", "dc:a6:32:00:00:77"),
		agent("nas", "maison", "eth0", "192.168.10.14", "24", "00:11:32:00:00:8a"), // nouvelle adresse
		agent("pi", "maison", "eth0", "192.168.10.30", "24", "b8:27:eb:00:00:10"),  // même adresse que « vieux »
	}
	t1 := t0.Add(5 * time.Minute)
	if err := s.Tour(ctx, t1); err != nil {
		t.Fatal(err)
	}
	var sansMAC int
	db.QueryRow(`SELECT COUNT(*) FROM ipam_adresses WHERE mac = ''`).Scan(&sansMAC)
	if sansMAC != 0 {
		t.Errorf("ligne sans MAC restée : %d", sansMAC)
	}
	// L'ancienne adresse n'est plus vue depuis plus de 20 min : changement.
	t2 := t1.Add(30 * time.Minute)
	if err := s.Tour(ctx, t2); err != nil {
		t.Fatal(err)
	}
	d, _ := Charger(ctx, db, reg, t2)
	if r := d.Resume(); r.Conflits != 1 {
		t.Errorf("conflits : %+v", r)
	}
	var textes []string
	for _, x := range d.ARegarder() {
		textes = append(textes, x.Genre+" "+x.Texte)
	}
	got := strings.Join(textes, "|")
	if !strings.Contains(got, "conflit 192.168.10.30") || !strings.Contains(got, "change nas : 192.168.10.12 → 192.168.10.14") {
		t.Errorf("à regarder : %s", got)
	}
	if res := d.Chercher("b8:27"); len(res) != 1 || res[0].Machine != "pi" {
		t.Errorf("recherche par MAC : %+v", res)
	}
}

// Désactivé : rien n'est lu ni écrit. Plafond : pas d'ajout au-delà,
// signalé. Ménage : ce qui n'est plus vu depuis l'historique est effacé.
func TestDesactivePlafondMenage(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	l := parc()
	s := &Suivi{DB: db, Lecteur: l}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM ipam_adresses`).Scan(&n)
	if n != 0 || LireEtat(ctx, db).Le != 0 {
		t.Fatalf("désactivé : %d adresses écrites", n)
	}
	reg := Defaut()
	reg.Actif = true
	activer(t, db, reg)
	// Plafond : 5 000 au moins ; on remplit la table d'adresses factices.
	tx, _ := db.Begin()
	for i := 0; i < LimitesPour(0).Adresses; i++ {
		a := netip.AddrFrom4([4]byte{10, 99, byte(i >> 8), byte(i)})
		tx.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, premiere, derniere) VALUES (?, '', ?, ?, ?)`, octets(a), a.String(), t0.Unix(), t0.Unix())
	}
	tx.Commit()
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	if e := LireEtat(ctx, db); !e.Plafond || e.Adresses != LimitesPour(0).Adresses {
		t.Errorf("plafond : %+v", e)
	}
	// Ménage : 91 jours plus tard, plus rien n'est vu.
	l[eAgents], l[eUniFi] = nil, nil
	if err := s.Tour(ctx, t0.Add(91*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(`SELECT COUNT(*) FROM ipam_adresses`).Scan(&n)
	var nr int
	db.QueryRow(`SELECT COUNT(*) FROM ipam_reseaux`).Scan(&nr)
	if n != 0 || nr != 0 {
		t.Errorf("ménage : %d adresses, %d sous-réseaux restants", n, nr)
	}
}

func TestReglages(t *testing.T) {
	if err := Defaut().Valider(); err != nil || Defaut().Actif {
		t.Fatalf("défaut : %v", err)
	}
	r := Defaut()
	r.HistoriqueJours, r.LibreJours = 10, 30
	if r.Valider() == nil {
		t.Error("historique plus court que « libre » accepté")
	}
	db := ouvrir(t)
	db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('ipam', '{"actif":true,"inconnu":1}', 0)`)
	if got, err := Lire(context.Background(), db); err == nil || got.Actif {
		t.Errorf("réglage abîmé : %+v %v", got, err)
	}
	if LimitesPour(500).Adresses != 50000 || LimitesPour(3).Reseaux != 200 {
		t.Error("limites")
	}
}

func TestNotes(t *testing.T) {
	for _, c := range []struct{ g, v, cle string }{
		{"a", " 192.168.1.10 ", "a:192.168.1.10"}, {"a", "::ffff:10.0.0.1", "a:10.0.0.1"},
		{"r", "192.168.10.0/24", "r:192.168.10.0/24"}, {"r", "192.168.10.5/24", ""}, {"a", "pas une ip", ""}, {"x", "1.2.3.4", ""},
	} {
		got, err := CleNote(c.g, c.v)
		if got != c.cle || (c.cle == "") != (err != nil) {
			t.Errorf("CleNote(%q, %q) = %q, %v", c.g, c.v, got, err)
		}
	}
	if _, err := NettoyerNote("ligne\nautre"); err == nil {
		t.Error("retour à la ligne accepté")
	}
	if _, err := NettoyerNote(strings.Repeat("é", NoteMax+1)); err == nil {
		t.Error("note trop longue acceptée")
	}
	db := ouvrir(t)
	ctx := context.Background()
	if err := EcrireNote(ctx, db, "a:192.168.1.10", "Imprimante du bureau", "lea", time.Now()); err != nil || LireNote(ctx, db, "a:192.168.1.10") != "Imprimante du bureau" {
		t.Fatal("note non écrite", err)
	}
	EcrireNote(ctx, db, "a:192.168.1.10", "", "lea", time.Now())
	if LireNote(ctx, db, "a:192.168.1.10") != "" {
		t.Error("note vide : doit être effacée")
	}
}

func TestPremieresLibres(t *testing.T) {
	p := netip.MustParsePrefix("172.16.5.0/28")
	prises := map[netip.Addr]bool{}
	for i := 1; i <= 14; i++ {
		prises[netip.AddrFrom4([4]byte{172, 16, 5, byte(i)})] = true
	}
	if got := premieresLibres(p, prises); got != "" {
		t.Errorf("tout pris : %q", got)
	}
	delete(prises, netip.MustParseAddr("172.16.5.14"))
	if got := premieresLibres(p, prises); got != "172.16.5.14" {
		t.Errorf("une seule libre : %q", got)
	}
	// Plages (SPEC § 230.3 : calcul sur les adresses prises).
	for _, c := range []struct {
		p       string
		prises  []string
		attendu string
	}{
		{"192.168.10.0/24", []string{"192.168.10.1", "192.168.10.2", "192.168.10.100"}, "192.168.10.3 à .99"},
		{"192.168.10.0/24", nil, "192.168.10.1 à .254"},
		{"192.168.10.0/24", []string{"192.168.10.254", "192.168.10.0", "10.0.0.1"}, "192.168.10.1 à .253"},
		{"10.0.0.0/8", []string{"10.0.0.1"}, "10.0.0.2 à 10.255.255.254"},
		{"10.0.0.0/31", []string{"10.0.0.0"}, "10.0.0.1"},
		{"10.0.0.5/32", nil, "10.0.0.5"},
		{"10.0.0.5/32", []string{"10.0.0.5"}, ""},
	} {
		m := map[netip.Addr]bool{}
		for _, a := range c.prises {
			m[netip.MustParseAddr(a)] = true
		}
		if got := premieresLibres(netip.MustParsePrefix(c.p), m); got != c.attendu {
			t.Errorf("%s %v : %q, attendu %q", c.p, c.prises, got, c.attendu)
		}
	}
	if taille(netip.MustParsePrefix("10.0.0.0/31")) != 2 || taille(p) != 14 {
		t.Error("taille")
	}
}

// Deux adresses de la même MAC vues en même temps (interfaces VLAN d'une
// même carte, retour du 08/12 : serveurs DHCP sur deux VLAN) : pas un
// changement d'adresse.
func TestVLANPasUnChangement(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := Defaut()
	reg.Actif = true
	activer(t, db, reg)
	l := parc()
	l[eAgents] = []alertes.Echantillon{
		agent("dhcp1", "maison", "eth0.65", "192.168.65.251", "24", "bc:24:11:00:00:01"),
		agent("dhcp1", "maison", "eth0.70", "192.168.70.251", "24", "bc:24:11:00:00:01"),
	}
	s := &Suivi{DB: db, Lecteur: l}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	for i := range 12 {
		if err := s.Tour(ctx, t0.Add(time.Duration(i)*5*time.Minute)); err != nil {
			t.Fatal(err)
		}
		d, _ := Charger(ctx, db, reg, t0.Add(time.Duration(i)*5*time.Minute))
		for _, x := range d.ARegarder() {
			if x.Genre == "change" {
				t.Fatalf("tour %d : faux changement : %s", i, x.Texte)
			}
		}
	}
}
