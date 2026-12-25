// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import "testing"

// modeleEssai applique un seul modèle (sans toucher au catalogue).
func modeleEssai(t *testing.T, fr, en, s string) string {
	t.Helper()
	m, ok := compiler(fr, en)
	if !ok {
		t.Fatalf("modèle refusé : %s", fr)
	}
	r, ok := m.appliquer(s, 3)
	if !ok {
		t.Fatalf("%q ne suit pas %q", s, fr)
	}
	return r
}

// Revue du 25/12, n° 67 : dans une phrase traduite, un nom ou une liste de
// ports n'est plus réécrit comme un nombre ou un mois.
func TestMessageNeChangePasLesNoms(t *testing.T) {
	for _, c := range []struct{ fr, en, s, veut string }{
		{"Erreurs sur le port %s (%s) de %s", "Errors on port %s (%s) of %s", "Erreurs sur le port 80,443 (x) de mars", "Errors on port 80,443 (x) of mars"},
		{"Le port %s refuse (testé depuis %s)", "Port %s refuses (tested from %s)", "Le port tcp/80,443 refuse (testé depuis mars)", "Port tcp/80,443 refuses (tested from mars)"},
		{"Service %s en échec sur %s", "Service %s failed on %s", "Service hier 2 j en échec sur nas mai", "Service hier 2 j failed on nas mai"},
		// Le texte anglais du catalogue reste tel quel.
		{"%d autres (5 000 par machine)", "%d more (5,000 per machine)", "12 autres (5 000 par machine)", "12 more (5,000 per machine)"},
		// Vraies valeurs : toujours à l'anglaise.
		{"%s a répondu en %s", "%s answered in %s", "web1 a répondu en 0,5 s", "web1 answered in 0.5 s"},
		{"%s : %s libres", "%s: %s free", "nas : 20,5 Go libres", "nas: 20.5 GB free"},
		{"%s : %s libres", "%s: %s free", "nas : ~3,25 Go / 1\u202f234 Go libres", "nas: ~3.25 GB / 1,234 GB free"},
		{"arrêt de %s", "down for %s", "arrêt de 4 j 2 h", "down for 4 d 2 h"},
		{"vu %s", "seen %s", "vu il y a 3 j", "seen 3 d ago"},
		{"vu %s", "seen %s", "vu 12 mars 2026 08:30", "seen 12 March 2026 08:30"},
		{"vu %s", "seen %s", "vu hier 23:52", "seen yesterday 23:52"},
		{"vu %s", "seen %s", "vu jamais", "seen never"},
		{"%s requêtes", "%s requests", "38\u202f214 requêtes", "38,214 requests"},
		{"erreurs : %s %%", "errors: %s %%", "erreurs : 12,75 %", "errors: 12.75 %"},
		{"en %.2f s", "in %.2f s", "en 0,75 s", "in 0.75 s"},
	} {
		if got := modeleEssai(t, c.fr, c.en, c.s); got != c.veut {
			t.Errorf("%q → %q, attendu %q", c.s, got, c.veut)
		}
	}
}
