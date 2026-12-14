// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"math"
	"strings"
	"testing"
)

func TestValiderDirect(t *testing.T) {
	d := Direct{CPU: 40, Coeurs: 8, Processus: []ProcessusDirect{{PID: 1, Nom: "a\x1b[31mb" + strings.Repeat("é", 80), CPU: 120}}}
	if err := d.Valider(); err != nil {
		t.Fatal(err)
	}
	if n := d.Processus[0].Nom; strings.ContainsRune(n, 0x1b) || len([]rune(n)) != 64 {
		t.Errorf("nom non nettoyé : %q", n)
	}
	for _, x := range []Direct{{CPU: 101}, {CPU: math.NaN()}, {NetRecu: -1}, {MemTotale: math.Inf(1)},
		{Processus: make([]ProcessusDirect, DirectMaxProcessus+1)}, {Processus: []ProcessusDirect{{PID: 0}}}} {
		if x.Valider() == nil {
			t.Errorf("accepté : %+v", x)
		}
	}
}

// Trafic web en direct (SPEC § 219, lot 2) : bornes et nettoyage.
func TestValiderDirectWeb(t *testing.T) {
	w := DirectWeb{Vues: 3,
		Sites:   []DirectWebSite{{Site: "a\x1b[2J" + strings.Repeat("é", 100), Serveur: "nginx"}},
		Chemins: []DirectCompte{{Nom: "/" + strings.Repeat("x", 500), N: 2, E4xx: 1}},
		Clients: []DirectCompte{{Nom: "192.0.2.1", N: 3}},
		Lignes:  []DirectLigne{{Site: "a", Chemin: "/b\nc", Code: 200, Duree: -1, Octets: -1, Client: "192.0.2.1"}}}
	if err := w.Valider(); err != nil {
		t.Fatal(err)
	}
	if s := w.Sites[0].Site; strings.ContainsRune(s, 0x1b) || len([]rune(s)) != DirectWebTexte {
		t.Errorf("site non nettoyé : %q", s)
	}
	if n := len([]rune(w.Chemins[0].Nom)); n != DirectWebChemin {
		t.Errorf("chemin : %d caractères", n)
	}
	if strings.ContainsRune(w.Lignes[0].Chemin, '\n') {
		t.Errorf("ligne non nettoyée : %q", w.Lignes[0].Chemin)
	}
	// Un agent fautif qui envoie du détail malgré le réglage : retiré.
	x := DirectWeb{SansDetail: true, Chemins: w.Chemins, Clients: w.Clients, Lignes: w.Lignes, Logiciels: []DirectCompte{{Nom: "curl", N: 1}}}
	if x.Valider() != nil || x.Chemins != nil || x.Clients != nil || x.Lignes != nil || len(x.Logiciels) != 1 {
		t.Errorf("sans détail : %+v", x)
	}
	y := DirectWeb{SansAdresses: true, Clients: []DirectCompte{{Nom: "192.0.2.1", N: 1}}, Lignes: []DirectLigne{{Client: "192.0.2.1", Duree: -1}}}
	if y.Valider() != nil || y.Clients != nil || y.Lignes[0].Client != "" {
		t.Errorf("sans adresses : %+v", y)
	}
	for _, z := range []DirectWeb{{Vues: -1}, {Sites: make([]DirectWebSite, DirectWebSites+1)}, {Lignes: make([]DirectLigne, DirectWebLignes+1)},
		{Chemins: make([]DirectCompte, DirectWebListe+1)}, {Codes: []DirectCompte{{N: 1, E4xx: 2}}},
		{Sites: []DirectWebSite{{Envoye: -5}}}, {Sites: []DirectWebSite{{Seaux: [DirectWebNbSeaux]int{-1}}}},
		{Lignes: []DirectLigne{{Code: 1000}}}, {Lignes: []DirectLigne{{Duree: math.NaN()}}}} {
		if z.Valider() == nil {
			t.Errorf("accepté : %+v", z)
		}
	}
	// Le relevé complet passe par la même validation.
	d := Direct{Web: &DirectWeb{Vues: -1}}
	if d.Valider() == nil {
		t.Error("relevé avec trafic web invalide accepté")
	}
}

func TestLireModeDirect(t *testing.T) {
	for _, c := range []struct {
		v           string
		reseau, web bool
	}{
		{"", false, false},
		{"reseau", true, false},
		{"web", true, true},
		{"reseau,web", true, true},
		{"complet,web", false, true},
		{"complet", false, false},
		{"inconnu", false, false},
	} {
		if r, w := LireModeDirect(c.v); r != c.reseau || w != c.web {
			t.Errorf("LireModeDirect(%q) = %v, %v ; attendu %v, %v", c.v, r, w, c.reseau, c.web)
		}
	}
}
