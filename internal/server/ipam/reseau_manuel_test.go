// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// Saisie d'un sous-réseau créé à la main (SPEC § 165).
func TestLireNouveauReseau(t *testing.T) {
	n, err := LireNouveauReseau(" 192.168.40.0/24 ", "VLAN caméras", "40", "maison")
	if err != nil || n.Prefixe.String() != "192.168.40.0/24" || n.Nom != "VLAN caméras" || n.VLAN != 40 || n.Site != "maison" {
		t.Fatalf("%+v %v", n, err)
	}
	if n, err := LireNouveauReseau("fd00:40::/64", "", "", ""); err != nil || n.VLAN != 0 {
		t.Fatalf("IPv6 sans VLAN : %+v %v", n, err)
	}
	for _, cas := range [][4]string{
		{"192.168.40.1/24", "", "", ""},     // pas l'adresse du réseau
		{"192.168.40.0/31", "", "", ""},     // trop petit
		{"10.0.0.0/7", "", "", ""},          // trop grand
		{"pas un réseau", "", "", ""},       // illisible
		{"192.168.40.0/24", "", "0", ""},    // VLAN hors bornes
		{"192.168.40.0/24", "", "4095", ""}, // VLAN hors bornes
		{"192.168.40.0/24", "", "4x", ""},   // VLAN illisible
		{"192.168.40.0/24", "a\nb", "", ""}, // nom sur deux lignes
		{"192.168.40.0/24", "", "", strings.Repeat("s", 65)},
	} {
		if _, err := LireNouveauReseau(cas[0], cas[1], cas[2], cas[3]); err == nil {
			t.Errorf("accepté : %q", cas)
		}
	}
}

// Créé : listé avec son nom et son VLAN, gardé par le ménage et par les
// tours ; refusé en double ; supprimé avec son nom. Un sous-réseau trouvé
// ne se supprime pas.
func TestReseauManuel(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := reglagesEtape2()
	activer(t, db, reg)
	s := &Suivi{DB: db, Lecteur: etape2()}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	creer := func(prefixe string) error {
		n, err := LireNouveauReseau(prefixe, "VLAN caméras", "40", "")
		if err != nil {
			t.Fatal(err)
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback() //nolint:errcheck // sans effet après Commit
		if err := CreerReseau(ctx, tx, n, 200, "admin", t0); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := creer("192.168.40.0/24"); err != nil {
		t.Fatal(err)
	}
	if err := creer("192.168.40.0/24"); !errors.Is(err, ErrExiste) {
		t.Errorf("double : %v", err)
	}
	if err := creer("192.168.10.0/24"); !errors.Is(err, ErrExiste) { // trouvé par les agents
		t.Errorf("sous-réseau trouvé recréé : %v", err)
	}
	// Bien après l'historique : toujours là, nom et VLAN gardés.
	tard := t0.Add(time.Duration(reg.HistoriqueJours+10) * 24 * time.Hour)
	if err := s.Tour(ctx, tard); err != nil {
		t.Fatal(err)
	}
	d, err := Charger(ctx, db, reg, tard)
	if err != nil {
		t.Fatal(err)
	}
	var vu *Reseau
	for _, r := range d.Reseaux("") {
		if r.Prefixe.String() == "192.168.40.0/24" {
			vu = &r
		}
	}
	if vu == nil || !vu.Manuel || vu.Nom != "VLAN caméras" || vu.VLAN != 40 || vu.Taille != 254 {
		t.Fatalf("sous-réseau créé : %+v", vu)
	}
	// Suppression : trouvé refusé ; créé retiré avec sa note.
	supprimer := func(p string) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback() //nolint:errcheck // sans effet après Commit
		if err := SupprimerReseau(ctx, tx, netip.MustParsePrefix(p)); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := supprimer("192.168.10.0/24"); !errors.Is(err, ErrPasManuel) {
		t.Errorf("sous-réseau trouvé supprimé : %v", err)
	}
	// Type choisi à la main : retiré avec le sous-réseau (SPEC § 230.2).
	if _, err := db.Exec(`INSERT INTO ipam_genres(prefixe, genre, par, le) VALUES ('192.168.40.0/24', 'dmz', 'admin', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := supprimer("192.168.40.0/24"); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = db.QueryRow(`SELECT (SELECT COUNT(*) FROM ipam_reseaux WHERE prefixe = '192.168.40.0/24') + (SELECT COUNT(*) FROM ipam_notes WHERE cle = 'r:192.168.40.0/24')
		+ (SELECT COUNT(*) FROM ipam_genres WHERE prefixe = '192.168.40.0/24')`).Scan(&n)
	if n != 0 {
		t.Errorf("restes après suppression : %d", n)
	}
	// Limite atteinte : refusé.
	n2, _ := LireNouveauReseau("192.168.41.0/24", "", "", "")
	tx, _ := db.BeginTx(ctx, nil)
	defer tx.Rollback() //nolint:errcheck // test
	if err := CreerReseau(ctx, tx, n2, 1, "admin", t0); err == nil || !strings.Contains(err.Error(), "limite") {
		t.Errorf("limite : %v", err)
	}
}
