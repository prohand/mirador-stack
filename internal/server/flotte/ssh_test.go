// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/base"
)

// Connexions SSH (demande du 27/11) : LAN ignoré, adresse nouvelle une
// fois, revue plus tard sans alerte, « C'est moi » partout, 90 jours.
func TestConnexionsSSH(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 11, 27, 21, 0, 0, 0, time.UTC)
	ev := func(ip string) protocole.EvenementAgent {
		return protocole.EvenementAgent{Type: protocole.EvenementSSH, Objet: ip, Texte: "admin · publickey"}
	}
	noter := func(machine, ip string, le time.Time) bool {
		n, err := NoterConnexionSSH(ctx, db, 1, machine, ev(ip), le)
		if err != nil {
			panic(err)
		}
		return n
	}
	for _, ip := range []string{"192.168.1.10", "10.0.0.1", "100.64.3.2", "fe80::1", "127.0.0.1", "::ffff:192.168.1.10"} {
		if noter("web1", ip, t0) {
			t.Errorf("%s : adresse locale signalée", ip)
		}
	}
	if !noter("web1", "198.51.100.23", t0) {
		t.Fatal("adresse nouvelle non signalée")
	}
	if noter("web1", "198.51.100.23", t0.Add(time.Hour)) {
		t.Error("même adresse signalée deux fois")
	}
	if !noter("web2", "198.51.100.23", t0) {
		t.Error("autre machine : adresse nouvelle pour elle")
	}
	// Journal des événements : une ligne par adresse nouvelle.
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM pannes WHERE type = 'ssh'`).Scan(&n)
	if n != 2 {
		t.Errorf("événements notés : %d", n)
	}
	// SPEC § 343 : connexions réussies des 24 h.
	if r, err := SSHReussies(ctx, db, t0.Add(2*time.Hour)); err != nil || len(r) != 2 || r[0].Adresse != "198.51.100.23" {
		t.Errorf("connexions des 24 h : %+v (%v)", r, err)
	}
	if r, _ := SSHReussies(ctx, db, t0.Add(26*time.Hour)); len(r) != 0 {
		t.Errorf("après 24 h : %+v", r)
	}
	l, _ := SSHNouvelles(ctx, db, t0.Add(time.Hour))
	if len(l) != 2 || l[0].Utilisateur != "admin · publickey" {
		t.Fatalf("séries à écrire : %+v", l)
	}
	if l, _ := SSHNouvelles(ctx, db, t0.Add(25*time.Hour)); len(l) != 0 {
		t.Errorf("tenue au-delà de 24 h : %+v", l)
	}
	// Revue après 90 jours : de nouveau nouvelle.
	if !noter("web1", "198.51.100.23", t0.Add(91*24*time.Hour)) {
		t.Error("revue après 90 jours : non signalée")
	}
	// Connue seulement sur web9 : web1 alerte encore.
	if _, err := AjouterSSHConnue(ctx, db, "198.51.100.23", "web9", "", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if l, _ := SSHNouvelles(ctx, db, t0.Add(91*24*time.Hour)); len(l) != 1 {
		t.Errorf("connue sur une autre machine : %+v", l)
	}
	// « C'est moi » sur toutes les machines (plage) : plus rien.
	if _, err := AjouterSSHConnue(ctx, db, "198.51.100.0/24", "", "box", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if l, _ := SSHNouvelles(ctx, db, t0.Add(91*24*time.Hour)); len(l) != 0 {
		t.Errorf("connue mais encore signalée : %+v", l)
	}
	if noter("web3", "198.51.100.23", t0) {
		t.Error("adresse connue signalée sur une autre machine")
	}
	for _, mauvaise := range []string{"pas une adresse", "0.0.0.0/0", "10.0.0.0/7", "2001::/8"} {
		if _, err := AjouterSSHConnue(ctx, db, mauvaise, "", "", "admin", t0); err == nil {
			t.Errorf("%q acceptée", mauvaise)
		}
	}
	cs, _ := ListerSSHConnues(ctx, db)
	if len(cs) != 2 || cs[0].Prefixe.String() != "198.51.100.0/24" || cs[1].Machine != "web9" {
		t.Fatalf("liste : %+v", cs)
	}
	// Plusieurs machines d'un coup (SPEC § 216) : une ligne chacune.
	if _, err := AjouterSSHConnues(ctx, db, "203.0.113.9", []string{"db1", "db2", "web9"}, "vpn", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if cs, _ = ListerSSHConnues(ctx, db); len(cs) != 5 {
		t.Fatalf("plusieurs machines : %+v", cs)
	}
	// Modifier : plage, machine, note ; doublon refusé.
	var id int64
	for _, c := range cs {
		if c.Machine == "db2" {
			id = c.ID
		}
	}
	if _, _, err := ModifierSSHConnue(ctx, db, id, "203.0.113.9", "db1", "", "admin", t0); err == nil {
		t.Error("doublon accepté")
	}
	av, ap, err := ModifierSSHConnue(ctx, db, id, "203.0.113.0/28", "", "bureau", "admin", t0)
	if err != nil || av != "203.0.113.9/32 (db2, vpn)" || ap != "203.0.113.0/28 (toutes les machines, bureau)" {
		t.Errorf("modification : %q → %q %v", av, ap, err)
	}
	if c, _ := LireSSHConnue(ctx, db, id); c.Machine != "" || c.Note != "bureau" || c.Prefixe.String() != "203.0.113.0/28" {
		t.Errorf("relue : %+v", c)
	}
	if _, _, err := ModifierSSHConnue(ctx, db, 9999, "203.0.113.9", "", "", "admin", t0); err == nil {
		t.Error("ligne inconnue modifiée")
	}
	if quoi, err := RetirerSSHConnue(ctx, db, cs[0].ID); err != nil || quoi != "198.51.100.0/24 (toutes les machines)" {
		t.Errorf("retrait : %q %v", quoi, err)
	}
}

// Ligne « adresse connue » retirée ou resserrée (SPEC § 320) : les adresses
// qu'elle couvrait alertent de nouveau.
func TestSSHConnueRetireeAlerteEncore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	noter := func(machine, ip string) bool {
		n, err := NoterConnexionSSH(ctx, db, 1, machine, protocole.EvenementAgent{Type: protocole.EvenementSSH, Objet: ip, Texte: "admin"}, t0)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := AjouterSSHConnue(ctx, db, "203.0.113.0/24", "", "", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := AjouterSSHConnue(ctx, db, "203.0.113.9", "web2", "", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if noter("web1", "203.0.113.9") || noter("web2", "203.0.113.9") || !noter("web1", "198.51.100.1") {
		t.Fatal("départ")
	}
	cs, _ := ListerSSHConnues(ctx, db)
	for _, c := range cs {
		if c.Machine == "" {
			if _, _, err := ModifierSSHConnue(ctx, db, c.ID, "203.0.113.128/25", "", "", "admin", t0); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !noter("web1", "203.0.113.9") {
		t.Error("plage resserrée : adresse encore prise pour connue")
	}
	if noter("web2", "203.0.113.9") || noter("web1", "198.51.100.1") {
		t.Error("adresse connue autrement, ou hors de la plage, oubliée")
	}
	if noter("web1", "203.0.113.200") {
		t.Error("adresse connue signalée")
	}
	for _, c := range cs {
		if c.Machine == "" {
			if _, err := RetirerSSHConnue(ctx, db, c.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !noter("web1", "203.0.113.200") {
		t.Error("ligne retirée : adresse encore prise pour connue")
	}
}

// Coupures renvoyées telles quelles : pas notées comme nouvelles (§ 320).
// Ancien nom d'une machine et nom réservé : refusés pour un token (§ 319).
func TestCoupuresDejaNoteesEtNomsReserves(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	if _, err := TokenManuel(ctx, db, "serveur", "admin", t0); err == nil {
		t.Error("nom réservé accepté")
	}
	if _, err := TokenManuel(ctx, db, "web1", "admin", t0); err != nil {
		t.Fatal(err)
	}
	var id int64
	_ = db.QueryRow(`SELECT id FROM machines WHERE nom = 'web1'`).Scan(&id)
	l := []protocole.Coupure{{Debut: t0.Add(-time.Hour).Unix(), Fin: t0.Unix(), Causes: []string{"dns"}, Echecs: 3}}
	for i, veut := range []int{1, 0} {
		if n, err := noterCoupures(ctx, db, id, l, t0); err != nil || len(n) != veut {
			t.Errorf("envoi %d : %d nouvelles (%v), attendu %d", i+1, len(n), err, veut)
		}
	}
}
