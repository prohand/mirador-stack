// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "testing"

func TestSyslogValider(t *testing.T) {
	bon := Syslog{Ecoute: "192.168.1.10:6514", NomCertificat: "syslog.lan.exemple.org",
		Emetteurs: []Emetteur{{Adresse: "192.168.1.20", Machine: "nas"}, {Adresse: "10.0.0.0/8", Machine: "nas"}, {Adresse: "fd00::5", Machine: "nas"}}}
	if err := bon.Valider([]string{"nas"}); err != nil {
		t.Fatal(err)
	}
	for nom, f := range map[string]func(s *Syslog){
		"écoute publique":           func(s *Syslog) { s.Ecoute = "203.0.113.5:6514" },
		"toutes les adresses":       func(s *Syslog) { s.Ecoute = "0.0.0.0:6514" },
		"boucle locale":             func(s *Syslog) { s.Ecoute = "127.0.0.1:6514" },
		"nom d'hôte":                func(s *Syslog) { s.Ecoute = "collecteur.lan:6514" },
		"port privilégié":           func(s *Syslog) { s.Ecoute = "192.168.1.10:514" },
		"nom de certificat":         func(s *Syslog) { s.NomCertificat = "Pas Un Nom" },
		"émetteur public":           func(s *Syslog) { s.Emetteurs = []Emetteur{{Adresse: "8.8.8.8", Machine: "nas"}} },
		"émetteur non rattaché":     func(s *Syslog) { s.Emetteurs = []Emetteur{{Adresse: "192.168.1.2", Machine: "autre"}} },
		"nom d'équipement invalide": func(s *Syslog) { s.Emetteurs = []Emetteur{{Adresse: "192.168.1.2", Machine: "a b"}} },
		"débit":                     func(s *Syslog) { s.Debit = -1 },
	} {
		s := bon
		s.Emetteurs = append([]Emetteur(nil), bon.Emetteurs...)
		f(&s)
		if err := s.Valider([]string{"nas"}); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
	if p, err := LireEmetteur("192.168.1.20"); err != nil || p.Bits() != 32 {
		t.Errorf("LireEmetteur : %v %v", p, err)
	}
	// Réseaux : tout le réseau doit être privé (relecture du 21/11).
	for _, bon := range []string{"192.168.1.0/24", "10.0.0.0/8", "172.16.0.0/12", "fd00::/8"} {
		if _, err := LireEmetteur(bon); err != nil {
			t.Errorf("%s refusé : %v", bon, err)
		}
	}
	for _, mauvais := range []string{"10.0.0.0/0", "192.168.1.0/1", "fd00::/0", "10.0.0.0/7", "172.16.0.0/8", "8.8.8.0/24"} {
		if _, err := LireEmetteur(mauvais); err == nil {
			t.Errorf("%s accepté", mauvais)
		}
	}
	c := Collecteur{Equipements: []string{"nas", "nas"}}
	if c.Valider() == nil {
		t.Error("équipement en double accepté")
	}
}

// NetFlow (SPEC § 146) : écoute privée sur le port 2055, exportateurs
// privés (une adresse chacun), 8 au plus, désactivé par défaut.
func TestNetFlowValider(t *testing.T) {
	if DefautCollecteur().Collecteur.NetFlow != nil {
		t.Fatal("NetFlow actif par défaut")
	}
	bon := NetFlow{Ecoute: "192.168.1.10:2055", Exportateurs: []Exportateur{{Adresse: "192.168.1.1", Machine: "fw"}, {Adresse: "fd00::1", Machine: "fw6"}}}
	if err := bon.Valider(); err != nil {
		t.Fatal(err)
	}
	// Équipement non rattaché : accepté ici (ignoré par le collecteur), pour
	// qu'un détachement ne fasse pas refuser toute la configuration.
	c := Collecteur{Equipements: []string{"nas"}, NetFlow: &bon}
	if err := c.Valider(); err != nil {
		t.Errorf("configuration refusée : %v", err)
	}
	trop := make([]Exportateur, MaxExportateurs+1)
	for i := range trop {
		trop[i] = Exportateur{Adresse: "10.0.0." + string(rune('1'+i)), Machine: "fw"}
	}
	for nom, f := range map[string]func(n *NetFlow){
		"écoute publique":      func(n *NetFlow) { n.Ecoute = "203.0.113.5:2055" },
		"toutes les adresses":  func(n *NetFlow) { n.Ecoute = "0.0.0.0:2055" },
		"boucle locale":        func(n *NetFlow) { n.Ecoute = "127.0.0.1:2055" },
		"sans port":            func(n *NetFlow) { n.Ecoute = "192.168.1.10" },
		"autre port":           func(n *NetFlow) { n.Ecoute = "192.168.1.10:9995" },
		"exportateur public":   func(n *NetFlow) { n.Exportateurs = []Exportateur{{Adresse: "8.8.8.8", Machine: "fw"}} },
		"exportateur réseau":   func(n *NetFlow) { n.Exportateurs = []Exportateur{{Adresse: "192.168.1.0/24", Machine: "fw"}} },
		"exportateur sans nom": func(n *NetFlow) { n.Exportateurs = []Exportateur{{Adresse: "192.168.1.1"}} },
		"nom invalide":         func(n *NetFlow) { n.Exportateurs = []Exportateur{{Adresse: "192.168.1.1", Machine: "a b"}} },
		"exportateur en double": func(n *NetFlow) {
			n.Exportateurs = append(n.Exportateurs, Exportateur{Adresse: "192.168.1.1", Machine: "x"})
		},
		"trop d'exportateurs": func(n *NetFlow) { n.Exportateurs = trop },
	} {
		n := bon
		n.Exportateurs = append([]Exportateur(nil), bon.Exportateurs...)
		f(&n)
		if err := n.Valider(); err == nil {
			t.Errorf("%s : accepté", nom)
		}
		if err := (&Collecteur{NetFlow: &n}).Valider(); err == nil {
			t.Errorf("%s : accepté dans la configuration du collecteur", nom)
		}
	}
}
