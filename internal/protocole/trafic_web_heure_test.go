// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"strings"
	"testing"
)

func heureValide() TraficWebHeure {
	return TraficWebHeure{Heure: 1_765_000_800, Sites: []TraficWebHeureSite{{
		Site: "exemple.org", Serveur: "nginx", Requetes: 100,
		Chemins:   []DirectCompte{{Nom: "/", N: 60}, {Nom: "/wp-login.php", N: 40, E4xx: 40}},
		Clients:   []DirectCompte{{Nom: "192.0.2.10", N: 50}, {Nom: "198.51.100.x", N: 30}, {Nom: "2001:db8:1::/48", N: 20}},
		Logiciels: []DirectCompte{{Nom: "Firefox", N: 100}},
		Codes:     []DirectCompte{{Nom: "200", N: 60}, {Nom: "404", N: 40, E4xx: 40}},
	}}}
}

func TestTraficWebHeureValider(t *testing.T) {
	h := heureValide()
	if err := h.Valider(); err != nil {
		t.Fatal(err)
	}
	// Textes nettoyés : chemin borné, caractères de contrôle retirés.
	h = heureValide()
	h.Sites[0].Chemins[0].Nom = "/" + strings.Repeat("a", 500)
	h.Sites[0].Logiciels[0].Nom = "Fire\x1bfox\n"
	if err := h.Valider(); err != nil {
		t.Fatal(err)
	}
	if n := len(h.Sites[0].Chemins[0].Nom); n > DirectWebChemin+4 {
		t.Errorf("chemin non borné : %d octets", n)
	}
	if strings.ContainsAny(h.Sites[0].Logiciels[0].Nom, "\x1b\n") {
		t.Errorf("logiciel non nettoyé : %q", h.Sites[0].Logiciels[0].Nom)
	}

	refus := map[string]func(h *TraficWebHeure){
		"heure pas ronde":  func(h *TraficWebHeure) { h.Heure += 60 },
		"heure nulle":      func(h *TraficWebHeure) { h.Heure = 0 },
		"aucun site":       func(h *TraficWebHeure) { h.Sites = nil },
		"trop de sites":    func(h *TraficWebHeure) { h.Sites = make([]TraficWebHeureSite, HeureWebSites+1) },
		"site sans nom":    func(h *TraficWebHeure) { h.Sites[0].Site = "\x00" },
		"requêtes < 0":     func(h *TraficWebHeure) { h.Sites[0].Requetes = -1 },
		"trop de chemins":  func(h *TraficWebHeure) { h.Sites[0].Chemins = make([]DirectCompte, HeureWebChemins+1) },
		"trop de clients":  func(h *TraficWebHeure) { h.Sites[0].Clients = make([]DirectCompte, HeureWebClients+1) },
		"N nul":            func(h *TraficWebHeure) { h.Sites[0].Codes[0].N = 0 },
		"4xx > N":          func(h *TraficWebHeure) { h.Sites[0].Codes[0].E4xx = 61 },
		"client pas IP":    func(h *TraficWebHeure) { h.Sites[0].Clients[0].Nom = "<script>" },
		"entrée sans nom":  func(h *TraficWebHeure) { h.Sites[0].Logiciels[0].Nom = "" },
		"chemin sans nom":  func(h *TraficWebHeure) { h.Sites[0].Chemins[0].Nom = "\n" },
		"N trop grand":     func(h *TraficWebHeure) { h.Sites[0].Codes[0].N = 2e9 },
		"requêtes énormes": func(h *TraficWebHeure) { h.Sites[0].Requetes = 2e9 },
	}
	for nom, f := range refus {
		h := heureValide()
		f(&h)
		if h.Valider() == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
}

func TestAdresseClient(t *testing.T) {
	for _, c := range []struct{ entree, attendu string }{
		{"192.0.2.10", "192.0.2.10"}, {"192.0.2.x", "192.0.2.0"}, {"2001:db8:1::/48", "2001:db8:1::"}, {"2001:db8::1", "2001:db8::1"},
	} {
		if a, ok := AdresseClient(c.entree); !ok || a.String() != c.attendu {
			t.Errorf("%q → %v %v", c.entree, a, ok)
		}
	}
	for _, x := range []string{"", "x", "<b>", "192.0.2", "1.2.x", "exemple.org"} {
		if _, ok := AdresseClient(x); ok {
			t.Errorf("%q accepté", x)
		}
	}
}

func TestMasquerClient(t *testing.T) {
	for _, c := range []struct{ entree, attendu string }{
		{"192.0.2.10", "192.0.2.x"}, {"::ffff:192.0.2.10", "192.0.2.x"}, {"192.0.2.x", "192.0.2.x"},
		{"2001:db8:1:2::5", "2001:db8:1::/48"}, {"2001:db8:1::/48", "2001:db8:1::/48"},
	} {
		if m, ok := MasquerClient(c.entree); !ok || m != c.attendu {
			t.Errorf("%q → %q %v, attendu %q", c.entree, m, ok, c.attendu)
		}
	}
	for _, x := range []string{"", "abc", "1.2.x", "a/b"} {
		if _, ok := MasquerClient(x); ok {
			t.Errorf("%q accepté", x)
		}
	}
}
