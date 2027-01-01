// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"strings"
	"testing"

	"mirador-stack/internal/server/auth"
)

// Préchargement des pages (R1, SPEC § 200) : en-tête sur les pages, règles
// servies avec le bon type, téléchargements et flux exclus, message
// « flash » gardé pour la vraie visite.
func TestPrechargement(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, _, h := b.get(c, "/machines")
	regles := strings.Trim(h.Get("Speculation-Rules"), `"`)
	if !strings.HasPrefix(regles, "/static/precharge.json?v=") {
		t.Fatalf("en-tête Speculation-Rules : %q", h.Get("Speculation-Rules"))
	}
	resp, corps := b.getAvec(c, regles)
	if resp.Header.Get("Content-Type") != "application/speculationrules+json" {
		t.Errorf("type : %q", resp.Header.Get("Content-Type"))
	}
	var doc map[string]any
	if err := json.Unmarshal(corps, &doc); err != nil {
		t.Fatal(err)
	}
	for _, exclu := range []string{"/logout", "/export", "/data/", "/live", "/settings/backups/download/", "[download]", `"moderate"`} {
		if !strings.Contains(string(corps), exclu) {
			t.Errorf("règles : %q absent", exclu)
		}
	}
	// Motif d'adresse : WebKit le relit pour chaque lien ajouté (SPEC § 604).
	if strings.Contains(string(corps), "href_matches") {
		t.Error("règles : « href_matches » fige WebKit sur une page en direct, utiliser le sélecteur")
	}
	// Flash : un préchargement ne le prend pas ; la visite l'affiche.
	b.c.sessions.Modifier(b.sessionDuClient(c).Empreinte, func(s *auth.Session) { s.Flash = "Réglage enregistré" }) // majuscule mise par flash (SPEC § 570)
	_, pre := b.getAvec(c, "/machines", "Sec-Purpose", "prefetch")
	if strings.Contains(string(pre), "églage enregistré") {
		t.Error("flash affiché dans une page préchargée")
	}
	if _, corps, _ := b.get(c, "/machines"); !strings.Contains(corps, "Réglage enregistré") {
		t.Error("flash perdu après un préchargement")
	}
}
