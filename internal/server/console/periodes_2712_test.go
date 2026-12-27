// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// SPEC § 450 : les liens des autres pages vers les logs disent « 7j » ou
// « 15min » ; la page répondait par une erreur, sans appliquer la période.
func TestPeriodeDesAutresPages(t *testing.T) {
	maintenant := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	for p, attendu := range map[string]struct {
		periode string
		duree   time.Duration
	}{
		"7j": {"7d", 7 * 24 * time.Hour}, "30j": {"30d", 30 * 24 * time.Hour}, "15min": {"15m", 15 * time.Minute},
		"24h": {"24h", 24 * time.Hour}, "7d": {"7d", 7 * 24 * time.Hour}, "": {"1h", time.Hour},
	} {
		f, err := lireFiltresLogs(url.Values{"periode": {p}}, maintenant)
		if err != nil || f.Periode != attendu.periode || f.Fin-f.Debut != attendu.duree.Milliseconds() {
			t.Errorf("%q : %q, %d ms, erreur %v", p, f.Periode, f.Fin-f.Debut, err)
		}
		if p == "" {
			continue
		}
		if _, periode, d, err := lireFiltres(&Tableau{}, url.Values{"periode": {p}}); err != nil || periode != attendu.periode || d != attendu.duree {
			t.Errorf("tableau, %q : %q, %v, erreur %v", p, periode, d, err)
		}
	}
	for _, p := range []string{"j", "min", "32j", "1min", "7jours", "-7j"} {
		if _, err := lireFiltresLogs(url.Values{"periode": {p}}, maintenant); err == nil {
			t.Errorf("%q acceptée", p)
		}
	}
}

// La période demandée est bien celle choisie dans la liste.
func TestLogsPeriodeChoisie(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/logs?periode=7j")
	if !strings.Contains(corps, `<option value="7d" selected>`) || strings.Contains(corps, "entre 5 min et 31 j") {
		t.Error("7j : période pas appliquée")
	}
}
