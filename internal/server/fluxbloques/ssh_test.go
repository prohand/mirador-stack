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
