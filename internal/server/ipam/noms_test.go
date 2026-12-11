// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// nomDe : nom affiché de l'adresse (une seule ligne attendue).
func nomDe(t *testing.T, s *Suivi, reg Reglages, quand time.Time, ip string) Adresse {
	t.Helper()
	d, err := Charger(context.Background(), s.DB, reg, quand)
	if err != nil {
		t.Fatal(err)
	}
	var vu []Adresse
	for _, a := range d.adresses {
		if a.IP.String() == ip {
			vu = append(vu, a)
		}
	}
	if len(vu) != 1 {
		t.Fatalf("%s : %d ligne(s) : %+v", ip, len(vu), vu)
	}
	return vu[0]
}

// Priorité des noms (SPEC § 164) : même adresse et même MAC nommées par
// UniFi et par le DHCP. Défaut : l'alias UniFi ; réglage « dhcp » : le
// bail ; nom d'hôte UniFi (pas d'alias) : toujours après le bail.
func TestPrioriteNoms(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := reglagesEtape2()
	activer(t, db, reg)
	l := etape2()
	l[eBaux] = []alertes.Echantillon{
		ech("adresse", "192.168.10.77", "mac", "3c:22:fb:00:00:07", "nom", "android-4f2a"),
		ech("adresse", "192.168.10.78", "mac", "3c:22:fb:00:00:08", "nom", "pc-salon"),
	}
	l[eClientsUniFi] = []alertes.Echantillon{
		ech("name", "Téléphone de Léa", "alias", "true", "ip", "192.168.10.77", "mac", "3c:22:fb:00:00:07", "site_name", "maison"),
		ech("name", "DESKTOP-8H2K", "alias", "false", "ip", "192.168.10.78", "mac", "3c:22:fb:00:00:08", "site_name", "maison"),
	}
	s := &Suivi{DB: db, Lecteur: l}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	if a := nomDe(t, s, reg, t0, "192.168.10.77"); a.Nom != "Téléphone de Léa" || a.Sources&(SourceUniFi|SourceDHCP) != SourceUniFi|SourceDHCP {
		t.Errorf("alias UniFi attendu : %+v", a)
	}
	if a := nomDe(t, s, reg, t0, "192.168.10.78"); a.Nom != "pc-salon" {
		t.Errorf("bail attendu avant le nom d'hôte UniFi : %+v", a)
	}
	// Réglage « dhcp » : le bail passe devant l'alias au tour suivant.
	reg.NomsPriorite = PrioriteDHCP
	activer(t, db, reg)
	t1 := t0.Add(Rythme)
	if err := s.Tour(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if a := nomDe(t, s, reg, t1, "192.168.10.77"); a.Nom != "android-4f2a" {
		t.Errorf("bail attendu : %+v", a)
	}
	// Collecteur d'avant l'étiquette « alias » : nom compté comme alias.
	reg.NomsPriorite = PrioriteUniFi
	activer(t, db, reg)
	l[eClientsUniFi] = []alertes.Echantillon{
		ech("name", "Téléphone de Léa", "ip", "192.168.10.77", "mac", "3c:22:fb:00:00:07", "site_name", "maison"),
	}
	t2 := t1.Add(Rythme)
	if err := s.Tour(ctx, t2); err != nil {
		t.Fatal(err)
	}
	if a := nomDe(t, s, reg, t2, "192.168.10.77"); a.Nom != "Téléphone de Léa" {
		t.Errorf("ancien collecteur : alias attendu : %+v", a)
	}
}

// Nom saisi à la main (SPEC § 164) : nom par défaut, remplacé par celui
// d'une source ; il rend l'appareil connu (pas d'alerte « inconnu »).
func TestNomSaisi(t *testing.T) {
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
	cle, err := CleNote("n", "192.168.10.77")
	if err != nil || cle != "n:192.168.10.77" {
		t.Fatalf("clé : %q %v", cle, err)
	}
	if err := EcrireNote(ctx, db, cle, "Téléphone perso", "admin", t0); err != nil {
		t.Fatal(err)
	}
	a := nomDe(t, s, reg, t0, "192.168.10.77")
	if a.Nom != "Téléphone perso" || a.NomTrouve != "" || a.Inconnue() {
		t.Errorf("nom saisi attendu : %+v", a)
	}
	// Une source donne un nom : il passe devant le nom saisi, gardé à part.
	l[eBaux] = []alertes.Echantillon{ech("adresse", "192.168.10.77", "mac", "3c:22:fb:00:00:07", "nom", "android-4f2a")}
	t1 := t0.Add(Rythme)
	if err := s.Tour(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if a := nomDe(t, s, reg, t1, "192.168.10.77"); a.Nom != "android-4f2a" || a.NomSaisi != "Téléphone perso" {
		t.Errorf("nom de la source attendu : %+v", a)
	}
}

// Pas d'alerte pour un appareil qui a un nom saisi.
func TestNomSaisiPasInconnu(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := reglagesEtape2()
	activer(t, db, reg)
	s := &Suivi{DB: db, Lecteur: etape2()}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	if err := EcrireNote(ctx, db, "n:192.168.10.77", "Téléphone perso", "admin", t0); err != nil {
		t.Fatal(err)
	}
	t1 := t0.Add(15 * time.Minute)
	if err := s.Tour(ctx, t1); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // lecture
	inc, err := nouveauxInconnus(ctx, tx, t1)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range inc {
		if i.adresse == "192.168.10.77" {
			t.Errorf("appareil nommé à la main signalé inconnu : %+v", inc)
		}
	}
}

// Réglages : priorité des noms bornée ; anciens réglages (sans le champ) :
// alias UniFi d'abord.
func TestReglagePrioriteNoms(t *testing.T) {
	r := Defaut()
	if r.NomsPriorite != PrioriteUniFi {
		t.Fatalf("défaut : %q", r.NomsPriorite)
	}
	r.NomsPriorite = "autre"
	if r.Valider() == nil {
		t.Error("priorité inconnue acceptée")
	}
	db := ouvrir(t)
	ancien := Defaut()
	ancien.Actif = true
	b, _ := json.Marshal(ancien)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	delete(m, "noms_priorite")
	b, _ = json.Marshal(m)
	if _, err := db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?, ?, 0)`, Cle, string(b)); err != nil {
		t.Fatal(err)
	}
	lu, err := Lire(context.Background(), db)
	if err != nil || lu.NomsPriorite != PrioriteUniFi || !lu.Actif {
		t.Errorf("anciens réglages : %+v %v", lu, err)
	}
}

const eConnusUniFi = `max by (name, mac) (last_over_time(mirador_unifi_client_connu[15m]))`

// SPEC § 187 : nom saisi dans UniFi pour une MAC, l'appareil étant hors
// ligne (absent de « stat/sta ») : l'adresse vue par ARP le prend, au tour
// même (nommerParMAC) ou plus tard (nommerAnciennes : ligne déjà rangée, plus
// vue). Un nom déjà trouvé n'est pas remplacé par une ligne non vue.
func TestNomsConnusUniFi(t *testing.T) {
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
	if a := nomDe(t, s, reg, t0, "192.168.10.77"); a.NomTrouve != "" {
		t.Fatalf("sans nom au départ : %+v", a)
	}
	// Tour suivant : l'appareil n'est plus vu (hors ligne), le collecteur
	// envoie les clients connus (MAC en majuscules : remise en forme).
	l[eVoisins], l[eBaux] = nil, nil
	l[eConnusUniFi] = []alertes.Echantillon{
		ech("name", "Aspirateur Robot", "mac", "3C:22:FB:00:00:07"),
		ech("name", "Tablette", "mac", "aa:bb:cc:00:01:05"), // a déjà le nom du bail
		ech("name", "", "mac", "00:11:32:00:00:8a"),         // sans nom : ignoré
	}
	t1 := t0.Add(Rythme)
	if err := s.Tour(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if a := nomDe(t, s, reg, t1, "192.168.10.77"); a.NomTrouve != "Aspirateur Robot" {
		t.Errorf("ancienne ligne non nommée : %+v", a)
	}
	if a := nomDe(t, s, reg, t1, "192.168.20.105"); a.NomTrouve != "tablette-lea" {
		t.Errorf("nom du bail remplacé : %+v", a)
	}
	if e := LireEtat(ctx, db); e.ConnusUniFi != 2 {
		t.Errorf("état : %d clients connus", e.ConnusUniFi)
	}
	// Base neuve : voisin vu au même tour que le nom connu.
	db2 := ouvrir(t)
	activer(t, db2, reg)
	l2 := etape2()
	l2[eConnusUniFi] = l[eConnusUniFi]
	s2 := &Suivi{DB: db2, Lecteur: l2}
	if err := s2.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	if a := nomDe(t, s2, reg, t0, "192.168.10.77"); a.NomTrouve != "Aspirateur Robot" {
		t.Errorf("voisin du tour non nommé : %+v", a)
	}
}
