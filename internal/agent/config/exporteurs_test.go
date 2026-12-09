// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestExporteursValider(t *testing.T) {
	connus := map[string]bool{"nas": true, "onduleur": true}
	bon := Exporteur{Machine: "nas", Nom: "node", Adresse: "https://192.168.1.20:9100/metrics", Jeton: "abc.def-123",
		Garder: "node_(cpu|memory)_.*", Intervalle: Duree(30 * time.Second)}
	if err := validerExporteurs([]Exporteur{bon, {Machine: "onduleur", Nom: "nut", Adresse: "http://nut.lan:9199/ups_metrics?ups=onduleur"}}, connus); err != nil {
		t.Fatalf("réglage correct refusé : %v", err)
	}
	for nom, changer := range map[string]func(e *Exporteur){
		"équipement non rattaché": func(e *Exporteur) { e.Machine = "autre" },
		"nom vide":                func(e *Exporteur) { e.Nom = "" },
		"nom majuscules":          func(e *Exporteur) { e.Nom = "Node" },
		"nom réservé snmp":        func(e *Exporteur) { e.Nom = "snmp" },
		"nom réservé collecteur":  func(e *Exporteur) { e.Nom = "mirador-collector" },
		"schéma ftp":              func(e *Exporteur) { e.Adresse = "ftp://192.168.1.20/metrics" },
		"identifiants":            func(e *Exporteur) { e.Adresse = "https://a:b@192.168.1.20/metrics" },
		"fragment":                func(e *Exporteur) { e.Adresse = "https://192.168.1.20/metrics#x" },
		"adresse publique":        func(e *Exporteur) { e.Adresse = "https://8.8.8.8/metrics" },
		"boucle locale":           func(e *Exporteur) { e.Adresse = "http://127.0.0.1:9100/metrics" },
		"métadonnées cloud":       func(e *Exporteur) { e.Adresse = "http://169.254.169.254/latest" },
		"jeton en http":           func(e *Exporteur) { e.Adresse = "http://192.168.1.20:9100/metrics" },
		"jeton avec espace":       func(e *Exporteur) { e.Jeton = "Bearer abc" },
		"jeton trop long":         func(e *Exporteur) { e.Jeton = strings.Repeat("a", 5000) },
		"chiffré trop long":       func(e *Exporteur) { e.Jeton = PrefixeSecretChiffre + strings.Repeat("a", 600) },
		"empreinte en http": func(e *Exporteur) {
			e.Adresse, e.Jeton, e.Empreinte = "http://192.168.1.20/m", "", strings.Repeat("ab", 32)
		},
		"empreinte courte":     func(e *Exporteur) { e.Empreinte = "abcd" },
		"intervalle court":     func(e *Exporteur) { e.Intervalle = Duree(5 * time.Second) },
		"intervalle long":      func(e *Exporteur) { e.Intervalle = Duree(11 * time.Minute) },
		"filtre invalide":      func(e *Exporteur) { e.Garder = "node_(" },
		"filtre qui s'échappe": func(e *Exporteur) { e.Garder = "a)|(.*" },
		"filtre trop long":     func(e *Exporteur) { e.Garder = strings.Repeat("a", 201) },
	} {
		e := bon
		changer(&e)
		err := validerExporteurs([]Exporteur{e}, connus)
		if err == nil {
			t.Errorf("%s : accepté", nom)
		} else if strings.Contains(err.Error(), "abc.def-123") {
			t.Errorf("%s : jeton recopié dans le message", nom)
		}
	}
	if err := validerExporteurs([]Exporteur{bon, bon}, connus); err == nil {
		t.Error("doublon accepté")
	}
	trop := make([]Exporteur, MaxExporteurs+1)
	for i := range trop {
		trop[i] = bon
		trop[i].Nom = "e" + strconv.Itoa(i)
	}
	if err := validerExporteurs(trop, connus); err == nil {
		t.Error("trop d'exporteurs acceptés")
	}
}

// Clé « prom » relue par Valider (configuration du serveur), champ inconnu refusé.
func TestExporteursJSON(t *testing.T) {
	brut := `{"equipements":["nas"],"prom":[{"machine":"nas","nom":"node","adresse":"http://192.168.1.20:9100/metrics","intervalle":"1m"}]}`
	var c Collecteur
	if err := json.Unmarshal([]byte(brut), &c); err != nil {
		t.Fatal(err)
	}
	if err := c.Valider(); err != nil || len(c.Exporteurs) != 1 || time.Duration(c.Exporteurs[0].Intervalle) != time.Minute {
		t.Fatalf("relu : %+v %v", c.Exporteurs, err)
	}
}
