// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"encoding/json"
	"strings"
	"testing"
)

// Adresses montrées sans secret (SPEC § 304).
func TestCibleSansSecret(t *testing.T) {
	for cible, vue := range map[string]string{
		// Rien à cacher : rendu tel quel.
		"https://cloud.example.org/":     "https://cloud.example.org/",
		"http://nas":                     "http://nas",
		"http://nas:8080/etat":           "http://nas:8080/etat",
		"http://nas:/etat":               "http://nas:/etat",
		"https://social.example/@equipe": "https://social.example/@equipe",
		"https://npm.example/@a/b@1.2":   "https://npm.example/@a/b@1.2",
		"http://nas:8080/@a":             "http://nas:8080/@a",
		"https://[fd00::5]/":             "https://[fd00::5]/",
		"https://[fd00::5]:8443/x":       "https://[fd00::5]:8443/x",
		"hote.lan:443":                   "hote.lan:443",
		"192.168.1.1":                    "192.168.1.1",
		"/srv/sauvegardes/a#b@c?":        "/srv/sauvegardes/a#b@c?",
		"":                               "",
		// Requête, ancre, identifiants.
		"https://h.example/api?token=SECRET":          "https://h.example/api…",
		"https://h.example?mail=a@b&k=SECRET":         "https://h.example…",
		"https://h.example/#SECRET":                   "https://h.example/…",
		"https://u:SECRET@h.example/api?token=SECRET": "https://h.example/api…",
		"https://SECRET@h.example":                    "https://h.example",
		"https://u:SECRET@[fd00::5]:8443/x":           "https://[fd00::5]:8443/x",
		// Mots de passe tapés sans être encodés.
		"https://u:SECRET@SECRET@h.example/":                  "https://h.example/",
		"https://u:SECRET/SECRET@h.example/x":                 "https://…h.example/x",
		"https://u:SECRET?SECRET@h.example/x":                 "https://…",
		"https://u:SECRET#SECRET@h.example/x":                 "https://…",
		"https://u:SECRET@SECRET/SECRET@h.example/x?k=SECRET": "https://…h.example/x…",
		"https://u:SECRET@SECRET?SECRET@h.example/x":          "https://…",
		`https://u:SECRET\SECRET@h.example/x`:                 "https://…h.example/x",
		"https://u:SECRET":                                    "https://…",
	} {
		got := CibleSansSecret(cible)
		if got != vue {
			t.Errorf("%s → %s, attendu %s", cible, got, vue)
		}
		if strings.Contains(got, "SECRET") {
			t.Errorf("%s : secret montré (%s)", cible, got)
		}
	}
}

func TestTexteSansSecret(t *testing.T) {
	for texte, vu := range map[string]string{
		"Sonde nas en échec (https://u:SECRET@h/x?k=SECRET)":                                     "Sonde nas en échec (https://h/x…)",
		"Sonde nas en échec (https://h/x)":                                                       "Sonde nas en échec (https://h/x)",
		"https://u:SECRET@h.example. Voir http://nas:8080, merci.":                               "https://h.example. Voir http://nas:8080, merci.",
		`<i>https://h/?a=SECRET&amp;b=SECRET</i> <a href="https://m.example/alerts/12">Voir</a>`: `<i>https://h/…</i> <a href="https://m.example/alerts/12">Voir</a>`,
		"message coupé https://u:SECR…":                                                          "message coupé https://…",
		"rien à voir":                                                                            "rien à voir",
	} {
		if got := TexteSansSecret(texte); got != vu {
			t.Errorf("%s → %s, attendu %s", texte, got, vu)
		}
	}
}

func TestJSONSansSecret(t *testing.T) {
	brut, _ := json.Marshal([]Sonde{
		{Nom: "a", Type: HTTP, Cible: "https://u:SECRET@h/x?a=1&b=SECRET", Depuis: ServeurLocal, Contenu: "a < b"},
		{Nom: "b", Type: TCP, Cible: "nas:22", Depuis: ServeurLocal},
	})
	got := JSONSansSecret(string(brut))
	if strings.Contains(got, "SECRET") {
		t.Fatalf("secret gardé : %s", got)
	}
	var l []Sonde
	if err := json.Unmarshal([]byte(got), &l); err != nil || len(l) != 2 || l[0].Cible != "https://h/x…" || l[0].Contenu != "a < b" || l[1].Cible != "nas:22" {
		t.Fatalf("document abîmé (%v) : %s", err, got)
	}
	for doc, vu := range map[string]string{
		// Reste intact : ordre, espaces, nombres.
		`{"z": 1.50,  "a":"https://h/x"}`:                          `{"z": 1.50,  "a":"https://h/x"}`,
		`{"z": 1.50,  "a":"https://h/x?k=S" , "b":[1]}`:            `{"z": 1.50,  "a":"https://h/x…" , "b":[1]}`,
		`{"jours":14} {"adresses":["https://h/?k=S contient=ok"]}`: `{"jours":14} {"adresses":["https://h/… contient=ok"]}`,
		`{"a":"https:\/\/u:S@h\/x"}`:                               `{"a":"https://h/x"}`,
		`null`:                                                     `null`,
		``:                                                         ``,
		`illisible https://u:S@h/x`:                                `illisible https://h/x`,
		`{"a":"https://u:S@h/x"`:                                   `{"a":"https://h/x"`,
	} {
		if got := JSONSansSecret(doc); got != vu {
			t.Errorf("%s → %s, attendu %s", doc, got, vu)
		}
	}
}
