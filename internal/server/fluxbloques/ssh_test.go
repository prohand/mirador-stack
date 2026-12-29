// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"log/slog"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/stockage"
)

func ligneSSHD(host, msg string, autres ...string) stockage.Ligne {
	c := map[string]string{"job": "journal", "host": host, "unit": "ssh.service", "ident": "sshd"}
	for i := 0; i+1 < len(autres); i += 2 {
		c[autres[i]] = autres[i+1]
	}
	return stockage.Ligne{Msg: msg, Champs: c}
}

func TestLireSSHRate(t *testing.T) {
	for msg, veut := range map[string]string{
		"Failed password for root from 45.1.2.3 port 41822 ssh2":                                  "45.1.2.3",
		"Failed password for invalid user admin from 2a00:1450::5 port 5 ssh2":                    "2a00:1450::5",
		"Connection closed by authenticating user root 45.1.2.4 port 60022 [preauth]":             "45.1.2.4",
		"Disconnected from invalid user test 45.1.2.5 port 1 [preauth]":                           "45.1.2.5",
		"Failed password for invalid user x from 9.9.9.9 port 22 ssh2 from 45.1.2.6 port 7 ssh2":  "45.1.2.6", // nom piégé
		"Connection closed by invalid user x 9.9.9.9 port 22 [preauth] 45.1.2.7 port 8 [preauth]": "45.1.2.7",
		"Invalid user admin from 45.1.2.3 port 41822":                                             "", // comptée à la fermeture
		"Accepted publickey for admin from 45.1.2.3 port 52344 ssh2":                              "",
		"Failed password for root from 192.168.1.4 port 41822 ssh2":                               "",
		"Disconnected from user admin 45.1.2.5 port 1":                                            "",
		"error: Failed password for root from 45.1.2.3 port 41822 ssh2":                           "",
		"Failed password for root from 45.1.2.3 port 41822 ssh2 et la suite":                      "",
	} {
		a, ok := LireSSHRate(ligneSSHD("vps", msg))
		if ok != (veut != "") || ok && a.String() != veut {
			t.Errorf("%q : %v %v, attendu %q", msg, a, ok, veut)
		}
	}
	bon := "Failed password for root from 45.1.2.3 port 41822 ssh2"
	for _, x := range [][]string{{"unit", "session-3.scope"}, {"unit", "", "ident", "faux"}, {"container", "web"}, {"collecteur", "col1"}, {"job", "docker"}} {
		if _, ok := LireSSHRate(ligneSSHD("vps", bon, x...)); ok {
			t.Errorf("origine acceptée : %v", x)
		}
	}
	if _, ok := LireSSHRate(ligneSSHD("bsd", bon, "unit", "")); !ok {
		t.Error("FreeBSD : ident sshd refusé")
	}
}

func TestEchecsSSH(t *testing.T) {
	ctx := context.Background()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := NouveauxEchecsSSH(ctx, db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	e.Maintenant = func() time.Time { return t0 }
	lot := func(ip, host string, n int) {
		for range n {
			e.Lignes([]stockage.Ligne{ligneSSHD(host, "Failed password for root from "+ip+" port 4 ssh2")})
		}
	}
	lot("45.1.2.3", "vps1", 12)
	e.Ecrire(ctx)
	lot("45.1.2.3", "vps2", 9)
	lot("45.1.2.4", "vps1", 3)
	e.Ecrire(ctx)
	r, err := e.Insistantes(ctx, t0.Add(-7*24*time.Hour), 20, 10, "")
	if err != nil || len(r) != 1 || r[0] != (CompteSSH{"45.1.2.3", 21, 2, "vps1"}) {
		t.Fatalf("insistantes : %+v, %v", r, err)
	}
	if r, _ := e.Insistantes(ctx, t0, 1, 1, "45.1.2.4"); len(r) != 1 || r[0].N != 3 {
		t.Errorf("une adresse : %+v", r)
	}
	// Lignes pas encore écrites comptées aussi (alerte du § 343) ; détail
	// par machine (page d'une adresse, § 349).
	lot("45.1.2.3", "vps1", 4)
	if n, err := e.Echecs(ctx, t0, "45.1.2.3"); err != nil || n != 25 {
		t.Errorf("échecs avec l'attente : %d, %v", n, err)
	}
	if n, _ := e.Echecs(ctx, t0, "45.1.2.99"); n != 0 {
		t.Errorf("adresse inconnue : %d", n)
	}
	if d, err := e.ParMachine(ctx, "45.1.2.3", t0); err != nil || len(d) != 2 || d[0].Nom != "vps1" || d[0].N != 12 || d[1].N != 9 {
		t.Errorf("par machine : %+v, %v", d, err)
	}
	// Total par jour, attente comprise (courbe de la page Cybersécurité, § 350).
	if j, err := e.ParJour(ctx, t0.Add(-6*24*time.Hour)); err != nil || len(j) != 1 || j["2026-12-24"] != 28 {
		t.Errorf("par jour : %v, %v", j, err)
	}
	// Mémoire bornée, puis oubli après 7 jours.
	for i := range 3000 {
		lot("45."+itoa(i/250)+"."+itoa(i%250)+".9", "vps1", 1)
	}
	if n := len(e.attente); n != maxSSHAttente {
		t.Errorf("%d couples en mémoire", n)
	}
	e.Ecrire(ctx)
	t0 = t0.Add(9 * 24 * time.Hour)
	e.Nettoyer(ctx)
	if r, _ := e.Insistantes(ctx, time.Unix(0, 0), 1, 10, ""); len(r) != 0 {
		t.Errorf("après 9 jours : %+v", r)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// Attaque sur SSH (SPEC § 516) : bien plus que d'habitude, machine par machine.
func TestAttaquesSSH(t *testing.T) {
	ctx := t.Context()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := NouveauxEchecsSSH(ctx, db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	debut := time.Now().Truncate(time.Hour)
	maintenant := debut.Add(4*24*time.Hour + 30*time.Minute)
	e.Maintenant = func() time.Time { return maintenant }
	port := 1000
	rater := func(machine string, avant time.Duration, n int) {
		var ls []stockage.Ligne
		for range n {
			port++
			l := ligneSSHD(machine, "Failed password for root from 45.1.2.3 port "+strconv.Itoa(port)+" ssh2")
			l.T = maintenant.Add(-avant).UnixMilli()
			ls = append(ls, l)
		}
		e.Lignes(ls)
	}
	rater("calme", time.Hour, 99)       // pas assez
	rater("neuve", 2*time.Hour, 120)    // jamais visée : attaque
	rater("bruyante", 50*time.Hour, 80) // habitude : 80 par heure
	rater("bruyante", time.Hour, 200)
	rater("habituee", 50*time.Hour, 50)
	rater("habituee", 3*time.Hour, 150)
	rater("etalee", time.Hour, 60) // 120, mais sur deux heures
	rater("etalee", 2*time.Hour, 60)
	rater("coupee", 40*time.Hour, 500) // lignes en retard : à leur heure
	rater("vieille", 40*24*time.Hour, 130)
	e.Ecrire(ctx)
	l, err := e.Attaques(ctx, maintenant)
	if err != nil || len(l) != 3 || l["neuve"] != 120 || l["habituee"] != 150 || l["vieille"] != 130 { // heure impossible : celle de la réception
		t.Fatalf("%v (%v)", l, err)
	}
	// Deux écritures s'ajoutent ; un jour après, plus rien.
	rater("calme", time.Hour, 1)
	e.Ecrire(ctx)
	if l, _ := e.Attaques(ctx, maintenant); l["calme"] != 100 {
		t.Errorf("deux écritures : %v", l)
	}
	if l, _ := e.Attaques(ctx, maintenant.Add(25*time.Hour)); len(l) != 0 {
		t.Errorf("encore là le lendemain : %v", l)
	}
	// Le ménage garde le repère du début.
	maintenant = maintenant.Add(20 * 24 * time.Hour)
	e.Nettoyer(ctx)
	n := 0
	if _ = db.QueryRow(`SELECT count(*) FROM ssh_heures`).Scan(&n); n != 1 {
		t.Errorf("%d lignes après ménage, 1 attendue", n)
	}
	if err := creerHeuresSSH(ctx, db, maintenant); err != nil {
		t.Fatal(err)
	}
	if _ = db.QueryRow(`SELECT count(*) FROM ssh_heures`).Scan(&n); n != 1 {
		t.Error("repère écrit deux fois")
	}
}

// Attaque lente (SPEC § 517) : beaucoup d'adresses, deux essais chacune.
func TestAttaquesLentes(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := NouveauxEchecsSSH(t.Context(), db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	auj := time.Now().Unix()/secondesDuJour*secondesDuJour + 5*secondesDuJour
	poser := func(machine string, jours, n int) {
		t.Helper()
		if _, err := db.Exec(`WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < ?3)
			INSERT INTO ssh_echecs(jour, ip, machine, n) SELECT ?1, '45.1.' || (i / 250) || '.' || (i % 250), ?2, 2 FROM k`, auj-int64(jours)*secondesDuJour, machine, n); err != nil {
			t.Fatal(err)
		}
	}
	poser("calme", 0, 99)
	poser("neuve", 0, 150)
	poser("hier", 1, 300)
	poser("hier", 0, 320)     // suite de la même attaque : hier la dit déjà
	poser("habituee", 4, 60)  // 3 × 60 = 180
	poser("habituee", 0, 170) // pas assez
	poser("ancienne", 3, 400) // finie depuis trois jours
	poser("rapide", 0, 500)   // déjà dite par l'autre alerte
	if _, err := db.Exec(`INSERT INTO ssh_heures VALUES (?, 'rapide', 900)`, auj); err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(auj+3600, 0)
	l, err := e.AttaquesLentes(t.Context(), t0)
	if err != nil || len(l) != 2 || l["neuve"] != 150 || l["hier"] != 300 {
		t.Fatalf("%v (%v)", l, err)
	}
	if l, _ := e.AttaquesLentes(t.Context(), t0.AddDate(0, 0, 1)); len(l) != 1 || l["neuve"] != 150 {
		t.Errorf("le lendemain : %v", l) // « hier » continue au même rythme : c'est devenu l'habitude
	}
	if l, _ := e.AttaquesLentes(t.Context(), t0.AddDate(0, 0, 2)); len(l) != 0 {
		t.Errorf("deux jours après : %v", l)
	}
	if _, err := db.Exec(`UPDATE ssh_heures SET heure = ? WHERE machine = ''`, auj); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.AttaquesLentes(t.Context(), t0); len(l) != 0 {
		t.Errorf("trop tôt : %v", l)
	}
}

// Les deux premiers jours : l'habitude n'est pas connue.
func TestAttaquesSSHTropTot(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := NouveauxEchecsSSH(t.Context(), db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	for jours, veut := range map[int]int{1: 0, 3: 1} {
		if _, err := db.Exec(`INSERT OR REPLACE INTO ssh_heures VALUES (?, 'web1', 900)`, t0.AddDate(0, 0, jours).Unix()/3600*3600); err != nil {
			t.Fatal(err)
		}
		if l, err := e.Attaques(t.Context(), t0.AddDate(0, 0, jours).Add(time.Minute)); err != nil || len(l) != veut {
			t.Errorf("jour %d : %v (%v)", jours, l, err)
		}
		_, _ = db.Exec(`DELETE FROM ssh_heures WHERE machine != ''`)
	}
}

// Ports visés : tous pare-feu confondus, ou depuis un pays.
func TestPortsVises(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := Nouveau(t.Context(), Options{DB: db})
	if err != nil {
		t.Fatal(err)
	}
	h := time.Now().Unix() / 3600 * 3600
	if _, err := db.Exec(`INSERT INTO heures(heure, genre, a, b, n) VALUES (?1, 'o', 'fw', 'tcp/22', 5), (?1, 'o', 'vps', 'tcp/22', 4), (?1 - 3600, 'o', 'fw', 'tcp/23', 7),
		(?1, 'o', 'fw', 'autres', 99), (?1 - 90000, 'o', 'fw', 'udp/53', 50), (?1, 'x', 'CN', 'tcp/23', 3), (?1, 'x', 'FR', 'tcp/80', 8)`, h); err != nil {
		t.Fatal(err)
	}
	fin := time.Unix(h+60, 0)
	l, err := m.PortsVises(t.Context(), fin.Add(-2*time.Hour), fin, "", 5)
	if err != nil || len(l) != 2 || l[0].Nom != "tcp/22" || l[0].N != 9 || l[1].N != 7 {
		t.Fatalf("%+v (%v)", l, err)
	}
	if l, err := m.PortsVises(t.Context(), fin.Add(-2*time.Hour), fin, "CN", 5); err != nil || len(l) != 1 || l[0].Nom != "tcp/23" || l[0].N != 3 {
		t.Errorf("Chine : %+v (%v)", l, err)
	}
}

// 7 jours, 400 ports par heure ; puis 200 machines visées à chaque heure.
func BenchmarkPortsEtAttaques(b *testing.B) {
	db, err := base.Ouvrir(filepath.Join(b.TempDir(), "flux.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	m, err := Nouveau(b.Context(), Options{DB: db})
	if err != nil {
		b.Fatal(err)
	}
	e, err := NouveauxEchecsSSH(b.Context(), db, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	h := time.Now().Unix() / 3600 * 3600
	for _, r := range []string{
		`WITH RECURSIVE k(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM k WHERE i < 168*400-1) INSERT INTO heures(heure, genre, a, b, n) SELECT ?1 - (i / 400) * 3600, 'o', 'fw', 'tcp/' || (i % 400), 3 FROM k`,
		`WITH RECURSIVE k(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM k WHERE i < 168*200-1) INSERT INTO ssh_heures(heure, machine, n) SELECT ?1 - (i / 200) * 3600, 'm' || (i % 200), 9 FROM k`,
		`UPDATE ssh_heures SET heure = ?1 - 6*86400 WHERE machine = ''`} {
		if _, err := db.Exec(r, h); err != nil {
			b.Fatal(err)
		}
	}
	t := time.Unix(h+60, 0)
	b.Run("ports", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if l, _ := m.PortsVises(b.Context(), t.AddDate(0, 0, -7), t, "", 6); len(l) != 6 {
				b.Fatal(l)
			}
		}
	})
	if _, err := db.Exec(`WITH RECURSIVE k(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM k WHERE i < 39999)
		INSERT INTO ssh_echecs(jour, ip, machine, n) SELECT ?1 - (i % 8) * 86400, '45.' || (i / 62500) || '.' || (i / 250 % 250) || '.' || (i % 250), 'm' || (i % 20), 3 FROM k`, h/86400*86400); err != nil {
		b.Fatal(err)
	}
	b.Run("lentes", func(b *testing.B) { // 5 000 adresses par jour, le plus gardé
		b.ReportAllocs()
		for b.Loop() {
			if _, err := e.AttaquesLentes(b.Context(), t); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("attaques", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := e.Attaques(b.Context(), t); err != nil {
				b.Fatal(err)
			}
		}
	})
}
