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

// SNMP compatible maximum (SPEC § 214.6) : chaque version et chaque niveau
// n'acceptent que les champs qui lui servent ; sécurité affichée.
func TestSecuriteSNMP(t *testing.T) {
	base := func(c CibleSNMP) Collecteur {
		c.Machine, c.Adresse, c.Prereglage = "sw1", "192.168.1.2", "standard"
		return Collecteur{Equipements: []string{"sw1"}, SNMP: []CibleSNMP{c}}
	}
	bons := map[string]CibleSNMP{
		"v1":                {Version: "1", Communaute: "public"},
		"v2c":               {Version: "2c", Communaute: "lecture-seule"},
		"v3 défaut":         {Utilisateur: "mirador", Auth: "SHA", MotDePasse: "motdepasse", Chiffrement: "AES", CleChiffre: "clechiffre"},
		"v3 MD5 DES":        {Version: "3", Utilisateur: "m", Auth: "MD5", MotDePasse: "motdepasse", Chiffrement: "DES", CleChiffre: "clechiffre"},
		"v3 SHA384 AES192C": {Utilisateur: "m", Auth: "SHA384", MotDePasse: "motdepasse", Chiffrement: "AES192C", CleChiffre: "clechiffre"},
		"v3 authNoPriv":     {Niveau: "authNoPriv", Utilisateur: "m", Auth: "SHA256", MotDePasse: "motdepasse"},
		"v3 noAuthNoPriv":   {Niveau: "noAuthNoPriv", Utilisateur: "m"},
		"v2c chiffrée":      {Version: "2c", Communaute: PrefixeSecretChiffre + "abc"},
	}
	for nom, c := range bons {
		cc := base(c)
		if err := cc.Valider(); err != nil {
			t.Errorf("%s refusé : %v", nom, err)
		}
	}
	mauvais := map[string]CibleSNMP{
		"version inconnue":      {Version: "4", Communaute: "public"},
		"v2c sans communauté":   {Version: "2c"},
		"v2c communauté espace": {Version: "2c", Communaute: "a b"},
		"v2c avec utilisateur":  {Version: "2c", Communaute: "public", Utilisateur: "m"},
		"v3 avec communauté":    {Utilisateur: "m", Auth: "SHA", MotDePasse: "motdepasse", Chiffrement: "AES", CleChiffre: "clechiffre", Communaute: "public"},
		"v3 sans chiffrement":   {Utilisateur: "m", Auth: "SHA", MotDePasse: "motdepasse"},
		"v3 protocole inconnu":  {Utilisateur: "m", Auth: "SHA1", MotDePasse: "motdepasse", Chiffrement: "AES", CleChiffre: "clechiffre"},
		"v3 mot de passe court": {Utilisateur: "m", Auth: "SHA", MotDePasse: "court", Chiffrement: "AES", CleChiffre: "clechiffre"},
		"authNoPriv avec clé":   {Niveau: "authNoPriv", Utilisateur: "m", Auth: "SHA", MotDePasse: "motdepasse", Chiffrement: "AES", CleChiffre: "clechiffre"},
		"noAuthNoPriv avec mdp": {Niveau: "noAuthNoPriv", Utilisateur: "m", MotDePasse: "motdepasse"},
		"niveau inconnu":        {Niveau: "tout", Utilisateur: "m"},
		"v3 sans utilisateur":   {Niveau: "noAuthNoPriv"},
	}
	for nom, c := range mauvais {
		cc := base(c)
		if err := cc.Valider(); err == nil {
			t.Errorf("%s accepté", nom)
		}
	}
	for c, attendu := range map[*CibleSNMP]string{
		{Version: "2c"}: "clair", {Niveau: "noAuthNoPriv"}: "clair", {Niveau: "authNoPriv", Auth: "SHA256"}: "faible",
		{Auth: "MD5", Chiffrement: "AES"}: "faible", {Auth: "SHA", Chiffrement: "DES"}: "faible",
		{Auth: "SHA", Chiffrement: "AES"}: "chiffre", {Auth: "SHA512", Chiffrement: "AES256"}: "chiffre",
	} {
		if g := c.Securite(); g != attendu {
			t.Errorf("Securite(%+v) = %s, attendu %s", *c, g, attendu)
		}
	}
}
