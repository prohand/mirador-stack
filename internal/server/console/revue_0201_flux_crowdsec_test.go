// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/crowdsec/fausselapi"
)

// Revue du 02/01 : chaque essai échouait avant sa correction.

// Flux bloqués sur 30 jours : la fiche d'une adresse s'ouvre sur 7 jours, tout
// ce qui est gardé, et pas sur 24 heures.
func TestFicheAdresseDepuisTrenteJours(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	q := &req{r: (&http.Request{}).WithContext(t.Context()), s: b.sessionDuClient(cl)}
	q.u.Role = "admin"
	for periode, voulu := range map[string]string{"direct": "1", "1h": "1", "24h": "1", "7j": "7", "30j": "7"} {
		if x := (&donneesFlux{Periode: periode}).ficheAdresse(q); x != voulu {
			t.Errorf("%s : %q, %q attendu", periode, x, voulu)
		}
	}
}

// Export CrowdSec : une recherche fausse est refusée dans les deux vues, et le
// JSON garde les valeurs telles quelles (l'apostrophe est pour les tableurs).
func TestExportCrowdsecRechercheEtJSON(t *testing.T) {
	b := nouveauBanc(t)
	b.h.avancer(time.Since(b.h.maintenant())) // le faux CrowdSec vit à l'heure réelle
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	s, faux, adresse := b.crowdsecEssai(t)
	m := b.h.maintenant()
	faux.Ajouter(fausselapi.Alerte{T: m.Add(-time.Hour), Scenario: "=1+1", Machine: "vps", Valeur: "203.0.113.66", N: 6,
		Decisions: []fausselapi.Decision{{Origine: "crowdsec", Scenario: "=1+1", Fin: m.Add(3 * time.Hour)}}})
	b.post(cl, cheminCrowdsec, url.Values{"csrf": {b.csrf(cl, cheminCrowdsec)}, "action": {"enregistrer"}, "adresse": {adresse + "/v1/"}, "compte": {fausselapi.Compte}, "mdp": {fausselapi.MotDePasse}})
	if err := s.Tour(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	for _, vue := range []string{"alertes", "bannissements"} {
		if code, _, _ := b.get(cl, "/crowdsec.csv?vue="+vue+"&q=%29"); code != http.StatusBadRequest {
			t.Errorf("%s, recherche fausse : %d, 400 attendu", vue, code)
		}
		if _, corps, _ := b.get(cl, "/crowdsec.json?vue="+vue); !strings.Contains(corps, `"scenario":"=1+1"`) {
			t.Errorf("%s, JSON : %s", vue, corps)
		}
		if _, corps, _ := b.get(cl, "/crowdsec.csv?vue="+vue); !strings.Contains(corps, "'=1+1") {
			t.Errorf("%s, CSV pas protégé : %s", vue, corps)
		}
	}
}
