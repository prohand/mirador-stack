// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

const jetonTest = "lz_abcdefgh_jetondetest0123456789" // #nosec G101 -- faux jeton de test

func TestLeazoneValider(t *testing.T) {
	connus := map[string]bool{"dhcpdns01": true}
	bon := Leazone{Machine: "dhcpdns01", Adresse: "https://192.168.1.53", Jeton: jetonTest}
	if err := validerLeazone(&bon, connus); err != nil {
		t.Fatalf("réglage correct refusé : %v", err)
	}
	if err := validerLeazone(nil, connus); err != nil {
		t.Fatal(err)
	}
	for nom, changer := range map[string]func(l *Leazone){
		"équipement non rattaché": func(l *Leazone) { l.Machine = "autre" },
		"http":                    func(l *Leazone) { l.Adresse = "http://192.168.1.53" },
		"chemin":                  func(l *Leazone) { l.Adresse = "https://192.168.1.53/api" },
		"identifiants":            func(l *Leazone) { l.Adresse = "https://a@192.168.1.53" },
		"adresse publique":        func(l *Leazone) { l.Adresse = "https://8.8.8.8" },
		"jeton vide":              func(l *Leazone) { l.Jeton = "" },
		"jeton d'un autre format": func(l *Leazone) { l.Jeton = "Bearer abc" },
		"jeton avec espace":       func(l *Leazone) { l.Jeton = "lz_abc_def ghijklmnop" },
		"empreinte courte":        func(l *Leazone) { l.Empreinte = "abcd" },
		"empreinte majuscules":    func(l *Leazone) { l.Empreinte = strings.Repeat("AB", 32) },
		"intervalle court":        func(l *Leazone) { l.Intervalle = Duree(30 * time.Second) },
		"intervalle long":         func(l *Leazone) { l.Intervalle = Duree(31 * time.Minute) },
		"chiffré trop long":       func(l *Leazone) { l.Jeton = PrefixeSecretChiffre + strings.Repeat("a", 600) },
	} {
		l := bon
		changer(&l)
		err := validerLeazone(&l, connus)
		if err == nil {
			t.Errorf("%s : accepté", nom)
			continue
		}
		// Le jeton n'est jamais recopié dans un message.
		if strings.Contains(err.Error(), "jetondetest") {
			t.Errorf("%s : jeton dans l'erreur : %v", nom, err)
		}
	}
	for nom, changer := range map[string]func(l *Leazone){
		"empreinte":        func(l *Leazone) { l.Empreinte = strings.Repeat("ab", 32) },
		"nom d'hôte, port": func(l *Leazone) { l.Adresse = "https://dhcp.lan:8443" },
		"intervalle":       func(l *Leazone) { l.Intervalle = Duree(30 * time.Minute) },
		"jeton chiffré":    func(l *Leazone) { l.Jeton = PrefixeSecretChiffre + "AAAA" },
	} {
		l := bon
		changer(&l)
		if err := validerLeazone(&l, connus); err != nil {
			t.Errorf("%s : refusé : %v", nom, err)
		}
	}
	// Dans la configuration complète du collecteur : clé « leazone ».
	var c Collecteur
	brut := `{"equipements":["dhcpdns01"],"leazone":{"machine":"dhcpdns01","adresse":"https://192.168.1.53","jeton":"` + jetonTest + `","intervalle":"5m"},` +
		`"ipam_ping":{"reseaux":["192.168.1.0/24"],"intervalle":"2h"}}`
	if err := json.Unmarshal([]byte(brut), &c); err != nil {
		t.Fatal(err)
	}
	if err := c.Valider(); err != nil || c.Leazone == nil || c.PingIPAM == nil {
		t.Fatalf("configuration complète : %v", err)
	}
	c.Equipements = []string{"autre"}
	if err := c.Valider(); err == nil {
		t.Error("leazone d'un équipement non rattaché accepté")
	}
}

func TestPingIPAMAdresses(t *testing.T) {
	p := PingIPAM{Reseaux: []string{"192.168.1.0/24", "192.168.1.128/25", "10.0.0.5/32", "10.0.0.8/31", "192.168.2.7/30"}}
	a, err := p.Adresses()
	if err != nil {
		t.Fatal(err)
	}
	// /24 : 254 (réseau et diffusion sautés) ; /25 déjà compris ; /32 : 1 ;
	// /31 : 2 ; /30 : 2 (192.168.2.5 et .6, préfixe ramené au réseau).
	if len(a) != 254+1+2+2 {
		t.Fatalf("%d adresses", len(a))
	}
	if a[0].String() != "192.168.1.1" || a[253].String() != "192.168.1.254" || a[254].String() != "10.0.0.5" ||
		a[255].String() != "10.0.0.8" || a[256].String() != "10.0.0.9" || a[257].String() != "192.168.2.5" {
		t.Errorf("adresses : %v … %v", a[:2], a[253:])
	}
	// Limite : 4 096 adresses en tout (un /20 passe, un /19 non, 17 /24 non).
	if _, err := (&PingIPAM{Reseaux: []string{"10.1.0.0/20"}}).Adresses(); err != nil {
		t.Errorf("/20 refusé : %v", err)
	}
	var dixSept []string
	for i := range 17 {
		dixSept = append(dixSept, "10.2."+strconv.Itoa(i)+".0/24")
	}
	for nom, p := range map[string]PingIPAM{
		"/19":                {Reseaux: []string{"10.1.0.0/19"}},
		"17 /24":             {Reseaux: dixSept},
		"IPv6":               {Reseaux: []string{"fd00::/120"}},
		"pas un réseau":      {Reseaux: []string{"192.168.1.1"}},
		"boucle locale":      {Reseaux: []string{"127.0.0.0/24"}},
		"lien local":         {Reseaux: []string{"169.254.169.0/24"}},
		"multidiffusion":     {Reseaux: []string{"224.0.0.0/24"}},
		"diffusion générale": {Reseaux: []string{"255.255.255.255/32"}},
		"intervalle court":   {Reseaux: []string{"10.0.0.0/24"}, Intervalle: Duree(30 * time.Minute)},
		"intervalle long":    {Reseaux: []string{"10.0.0.0/24"}, Intervalle: Duree(25 * time.Hour)},
	} {
		if _, err := p.Adresses(); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
}
