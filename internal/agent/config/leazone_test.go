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
		// Serveurs de secours (cluster) : mêmes contrôles que le principal.
		"secours http":        func(l *Leazone) { l.Secours = []LeazoneSecours{{Adresse: "http://192.168.1.54"}} },
		"secours public":      func(l *Leazone) { l.Secours = []LeazoneSecours{{Adresse: "https://8.8.4.4"}} },
		"secours empreinte":   func(l *Leazone) { l.Secours = []LeazoneSecours{{Adresse: "https://192.168.1.54", Empreinte: "xyz"}} },
		"secours = principal": func(l *Leazone) { l.Secours = []LeazoneSecours{{Adresse: "https://192.168.1.53"}} },
		"secours en double": func(l *Leazone) {
			l.Secours = []LeazoneSecours{{Adresse: "https://192.168.1.54"}, {Adresse: "https://192.168.1.54"}}
		},
		"trop de secours": func(l *Leazone) {
			for i := range MaxSecoursLeazone + 1 {
				l.Secours = append(l.Secours, LeazoneSecours{Adresse: "https://192.168.1." + strconv.Itoa(60+i)})
			}
		},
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
		"secours": func(l *Leazone) {
			l.Secours = []LeazoneSecours{{Adresse: "https://192.168.1.54", Empreinte: strings.Repeat("cd", 32)}, {Adresse: "https://dhcpdns03.lan"}}
		},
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
	if _, err := (&PingIPAM{Reseaux: []string{"100.100.0.0/24"}}).Adresses(); err != nil {
		t.Errorf("réseau CGNAT (Tailscale) refusé : %v", err)
	}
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
		"publique":           {Reseaux: []string{"203.0.113.0/24"}},
		"à cheval":           {Reseaux: []string{"172.31.255.0/24", "172.32.0.0/24"}},
		"intervalle court":   {Reseaux: []string{"10.0.0.0/24"}, Intervalle: Duree(30 * time.Minute)},
		"intervalle long":    {Reseaux: []string{"10.0.0.0/24"}, Intervalle: Duree(25 * time.Hour)},
	} {
		if _, err := p.Adresses(); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
}

// Serveurs : principal puis secours, chacun avec son adresse et son
// empreinte ; le reste (équipement, jeton, intervalle) est commun.
func TestLeazoneServeurs(t *testing.T) {
	l := Leazone{Machine: "dhcpdns01", Adresse: "https://192.168.1.53", Jeton: jetonTest, Empreinte: strings.Repeat("ab", 32),
		Intervalle: Duree(time.Minute), Secours: []LeazoneSecours{{Adresse: "https://192.168.1.54"}}}
	s := l.Serveurs()
	if len(s) != 2 || s[0].Adresse != l.Adresse || s[0].Empreinte != l.Empreinte || s[0].Secours != nil {
		t.Fatalf("principal : %+v", s)
	}
	if s[1].Adresse != "https://192.168.1.54" || s[1].Empreinte != "" || s[1].Jeton != jetonTest || s[1].Machine != "dhcpdns01" || s[1].Intervalle != l.Intervalle {
		t.Fatalf("secours : %+v", s[1])
	}
	if len((Leazone{Adresse: "https://192.168.1.53"}).Serveurs()) != 1 {
		t.Fatal("sans secours : un seul serveur attendu")
	}
}
