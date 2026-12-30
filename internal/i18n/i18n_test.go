// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import (
	"sync"
	"testing"
	"testing/fstest"
)

func TestValeur(t *testing.T) {
	for fr, en := range map[string]string{
		"il y a 3 min":      "3 min ago",
		"à l'instant":       "just now",
		"jamais":            "never",
		"dans 2 h 05":       "in 2 h 05",
		"20,5 Go":           "20.5 GB",
		"512 Ko":            "512 kB",
		"38 214":            "38,214",
		"1 234 567":         "1,234,567",
		"7 j":               "7 d",
		"il y a 3 j":        "3 d ago",
		"2 ans":             "2 years",
		"décembre 2026":     "December 2026",
		"aujourd'hui 03:43": "today 03:43",
		"12,5 Mo/s":         "12.5 MB/s",
		"230 Mio":           "230 MiB",
		"08/12 11:39":       "08/12 11:39",
		"3,7 %":             "3.7 %",
		"0,0 o":             "0.0 B",
		"12 o/s":            "12 B/s",
		"1,5 ko":            "1.5 kB",
		"2 octets":          "2 bytes",
	} {
		if got := Valeur(EN, fr); got != en {
			t.Errorf("Valeur(%q) = %q, attendu %q", fr, got, en)
		}
		if got := Valeur(FR, fr); got != fr {
			t.Errorf("français changé : %q", got)
		}
	}
}

func TestPluriel(t *testing.T) {
	for _, c := range []struct {
		l     Langue
		n     float64
		texte string
		want  string
	}{
		{FR, 0, "machine(s)", "machine"}, {FR, 1, "machine(s)", "machine"}, {FR, 2, "machine(s)", "machines"},
		{EN, 0, "machine(s)", "machines"}, {EN, 1, "address(es)", "address"}, {EN, 3, "address(es)", "addresses"},
		{FR, 3, "nouveau(x)", "nouveaux"},
	} {
		if got := Pluriel(c.l, c.n, c.texte); got != c.want {
			t.Errorf("Pluriel(%s, %v, %q) = %q", c.l, c.n, c.texte, got)
		}
	}
}

func TestDuNavigateur(t *testing.T) {
	for h, want := range map[string]Langue{"": FR, "en-US,en;q=0.9": EN, "de-DE,en;q=0.8,fr;q=0.5": EN,
		"fr-FR,fr;q=0.9,en;q=0.8": FR, "es": EN, "de-DE,de;q=0.9": EN, " ": FR} {
		if got := DuNavigateur(h); got != want {
			t.Errorf("%q → %s", h, got)
		}
	}
}

func TestCatalogue(t *testing.T) {
	if err := Erreur(); err != nil {
		t.Fatal(err)
	}
	f := fstest.MapFS{
		"en/a.json": {Data: []byte(`{"Bonjour":"Hello"}`)},
		"en/b.json": {Data: []byte(`{"Bonjour":"Hi"}`)},
	}
	if _, err := lireCatalogue(f); err == nil {
		t.Error("même clé traduite deux fois : pas d'erreur")
	}
	if T(FR, "Réglages") != "Réglages" || Tf(FR, "%d machines", 3) != "3 machines" {
		t.Error("français changé")
	}
}

func TestMessage(t *testing.T) {
	// Le vrai catalogue est relu pour les tests suivants.
	t.Cleanup(func() { charger, unModele, lesModeles = sync.Once{}, sync.Once{}, modeles{} })
	anglais = map[string]string{
		"réglages enregistrés":                 "settings saved",
		"%d règle(s) importée(s)":              "%d rule(s) imported",
		"fuseau %q inconnu (ex. Europe/Paris)": "unknown time zone %q (e.g. Europe/Paris)",
		"%s : %d adresse(s) gardée(s) sur %s":  "%[3]s: kept %[2]d address(es) of %[1]s",
		"%s a répondu en %.1f s":               "%s answered in %.1f s",
	}
	charger.Do(func() {})
	unModele = sync.Once{}
	for fr, en := range map[string]string{
		"réglages enregistrés":                          "settings saved",
		"3 règle(s) importée(s)":                        "3 rule(s) imported",
		`fuseau "Mars/Base" inconnu (ex. Europe/Paris)`: `unknown time zone "Mars/Base" (e.g. Europe/Paris)`,
		"agents : 12 adresse(s) gardée(s) sur 20":       "20: kept 12 address(es) of agents",
		"web1 a répondu en 0,5 s":                       "web1 answered in 0.5 s",
		"texte inconnu":                                 "texte inconnu",
	} {
		if got := Message(EN, fr); got != en {
			t.Errorf("Message(%q) = %q, attendu %q", fr, got, en)
		}
	}
	if Message(FR, "3 règle(s) importée(s)") != "3 règle(s) importée(s)" {
		t.Error("français changé")
	}
}

// BenchmarkMessageInconnu : pire cas, une phrase qu'aucun modèle ne
// reconnaît (tous les modèles qui commencent par une valeur sont essayés).
func BenchmarkMessageInconnu(b *testing.B) {
	_ = Message(EN, "x")
	for b.Loop() {
		_ = Message(EN, "une phrase que personne n'a jamais traduite, assez longue, 42 éléments")
	}
}

// BenchmarkMessageModele : une phrase reconnue par un modèle du catalogue.
func BenchmarkMessageModele(b *testing.B) {
	_ = Message(EN, "x")
	for b.Loop() {
		_ = Message(EN, "12 règle(s) importée(s)")
	}
}
