// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

var reSondeProposee = regexp.MustCompile(`name="p" value="([^"]*)"`)

// Même port sur deux adresses (revue du 02/01/2027) : les deux sondes
// proposées portaient le même nom, et rien n'était créé. La deuxième porte
// maintenant son adresse. Même chose si le nom est déjà pris par une sonde.
func TestSondesProposeesSurDeuxAdresses(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", "une longue phrase de passe")
	ctx, m := context.Background(), b.h.maintenant()
	if _, err := b.db.Exec(`INSERT INTO machines(id, nom, type, statut, site, cree_le, vu_le, capacites) VALUES
		(1, 'nas', 'agent', 'approuvee', 'maison', 1, ?, ''), (2, 'col1', 'collecteur', 'approuvee', 'maison', 1, ?, '')`, m.Unix(), m.Unix()); err != nil {
		t.Fatal(err)
	}
	if err := flotte.EnregistrerSondes(ctx, b.db, []essais.Sonde{{Nom: "SSH - nas", Type: essais.TCP, Cible: "nas.example.org:22", Depuis: "col1"}}, "test", m); err != nil {
		t.Fatal(err)
	}
	var series []serieTest
	for _, a := range [][2]string{{"10.0.0.5", "0"}, {"192.168.1.5", "1"}} {
		series = append(series, serieTest{[]string{"__name__", "mirador_adresse_info", "instance", "nas", "adresse", a[0], "interface", "eth" + a[1], "principale", a[1]}, constante(1)},
			serieTest{[]string{"__name__", "mirador_port_ecoute", "instance", "nas", "port", "443", "adresse", a[0], "protocole", "https"}, constante(1)})
	}
	series = append(series, serieTest{[]string{"__name__", "mirador_port_ecoute", "instance", "nas", "port", "22", "adresse", "*", "protocole", "ssh"}, constante(1)})
	b.metriquesSimulees(t, series)

	_, page, _ := b.get(c, "/machines/nas")
	var p []string
	for _, x := range reSondeProposee.FindAllStringSubmatch(page, -1) {
		p = append(p, x[1])
	}
	if len(p) != 3 {
		t.Fatalf("propositions : %q", p)
	}
	b.post(c, "/machines/nas/probes", url.Values{"csrf": {trouver(t, reCSRF, page)}, "depuis": {"col1"}, "action": {"ajouter"}, "p": p, "code": {b.code(secret)}})
	l, err := flotte.LireSondes(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	cibles := map[string]string{}
	for _, s := range l {
		cibles[s.Nom] = s.Cible
	}
	for nom, cible := range map[string]string{"SSH - nas": "nas.example.org:22", "SSH 192.168.1.5 - nas": "192.168.1.5:22",
		"HTTPS - nas": "https://192.168.1.5/", "HTTPS 10.0.0.5 - nas": "https://10.0.0.5/"} {
		if cibles[nom] != cible {
			t.Errorf("sonde « %s » : %q, attendu %q (%v)", nom, cibles[nom], cible, cibles)
		}
	}
}

// Nom libre : toujours accepté par la vérification des sondes et jamais en
// double, même avec une longue adresse IPv6 et une longue machine.
func TestNomDeSondeLibre(t *testing.T) {
	pris := map[string]bool{}
	machine := strings.Repeat("serveur-", 8)
	for range 30 {
		for _, a := range []string{"10.0.0.5", "fd00:1111:2222:3333:4444:5555:6666:7777", "fd00:1111:2222:3333:4444:5555:6666:7778"} {
			avant := len(pris)
			s := essais.Sonde{Nom: nomSondeLibre(nomSonde(machine, "HTTPS"), machine, a, pris), Type: essais.Ping, Cible: a, Depuis: "col1"}
			if err := s.Valider(); err != nil {
				t.Fatalf("%q : %v", s.Nom, err)
			}
			if len(pris) != avant+1 {
				t.Fatalf("nom en double : %q", s.Nom)
			}
		}
	}
}

// « Faite depuis » de la page d'ajout : dans la langue du compte.
func TestAjoutDeSondeEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", "une longue phrase de passe")
	m := b.h.maintenant()
	if _, err := b.db.Exec(`INSERT INTO machines(id, nom, type, statut, site, cree_le, vu_le, capacites) VALUES
		(1, 'nas', 'agent', 'approuvee', 'maison', 1, ?, ''), (2, 'col1', 'collecteur', 'approuvee', 'maison', 1, ?, '')`, m.Unix(), m.Unix()); err != nil {
		t.Fatal(err)
	}
	b.post(c, "/account/language", url.Values{"csrf": {b.csrf(c, "/probes")}, "langue": {"en"}})
	_, page, _ := b.get(c, "/probes?ajouter=nas")
	if strings.Contains(page, "collecteur col1") || !strings.Contains(page, "collector col1") {
		t.Errorf("« Run from » encore en français : %q", regexp.MustCompile(`<option[^>]*>[^<]*col1[^<]*`).FindAllString(page, -1))
	}
}

// Collecteur installé qui n'a encore rien envoyé : « jamais vu », pas
// « muet depuis 20 767 j ».
func TestSanteCollecteurJamaisVu(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", "une longue phrase de passe")
	if _, err := b.db.Exec(`INSERT INTO machines(id, nom, type, statut, cree_le) VALUES (1, 'col1', 'collecteur', 'approuvee', ?)`, b.h.maintenant().Unix()); err != nil {
		t.Fatal(err)
	}
	_, page, _ := b.get(c, "/mirador-health")
	if strings.Contains(page, "col1 muet") || !strings.Contains(page, "col1 : jamais vu, aucune donnée reçue") {
		t.Errorf("en français : %q", regexp.MustCompile(`col1 (muet|:)[^<]*`).FindAllString(page, -1))
	}
	b.post(c, "/account/language", url.Values{"csrf": {b.csrf(c, "/probes")}, "langue": {"en"}})
	if _, page, _ = b.get(c, "/mirador-health"); !strings.Contains(page, "col1: never seen, no data received") {
		t.Errorf("en anglais : %q", regexp.MustCompile(`col1[: ][^<]*`).FindAllString(page, -1))
	}
}
