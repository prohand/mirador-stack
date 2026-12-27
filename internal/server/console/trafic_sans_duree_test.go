// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Retour du 27/12 (SPEC § 460) : « aucune requête » écrit alors qu'il y en
// avait 5 par minute, dans un journal sans durée.
func TestCourbeSansDuree(t *testing.T) {
	T := []int64{60000, 120000, 180000}
	seaux := []alertes.Courbe{{Etiquettes: labels.FromStrings("le", "2.5"), T: T, V: []float64{0.01, 0, 0}},
		{Etiquettes: labels.FromStrings("le", "+Inf"), T: T, V: []float64{0.01, 0, 0}}}
	codes := []alertes.Courbe{{Etiquettes: labels.FromStrings("classe", "2xx"), T: T, V: []float64{4, 4.7, 0}},
		{Etiquettes: labels.FromStrings("classe", "4xx"), T: T, V: []float64{0.6, 0.6, 0}}}
	j := jsonLatenceTW(&req{l: i18n.FR}, T, latenceTW(seaux), codes)
	if !slices.Equal(j.Calme, []int{1, 2}) || !slices.Equal(j.SansDuree, []int{1}) {
		t.Errorf("sans mesure %v, dont requêtes sans durée %v", j.Calme, j.SansDuree)
	}
	if !slices.Equal(j.Nb, []float64{0.6, 0, 0}) || !slices.Equal(j.Total, []float64{4.6, 5.3, 0}) {
		t.Errorf("mesurées %v sur %v", j.Nb, j.Total)
	}
}

// La phrase sous la courbe : part des requêtes mesurées, machines sans durée.
func TestPhraseSansDuree(t *testing.T) {
	site := func(m string, total, mesurees, autre float64, tcp bool) siteTW {
		return siteTW{ligneSiteTW: ligneSiteTW{Machine: m, total: total, TCP: tcp}, mesurees: mesurees, parClasse: map[string]float64{"autre": autre}}
	}
	q := &req{l: i18n.FR}
	for nom, c := range map[string]struct {
		l []siteTW
		v string
	}{
		"deux machines": {[]siteTW{site("web", 80, 0, 0, false), site("web", 5, 0, 0, false), site("mail", 15, 15, 0, false)},
			"Durée connue pour 15,0 % des requêtes. Journal sans durée sur : web."},
		"toutes":     {[]siteTW{site("web", 100, 98, 0, false)}, ""},
		"aucune":     {[]siteTW{site("web", 100, 0, 0, false)}, ""},
		"TCP à part": {[]siteTW{site("lb", 900, 0, 0, true), site("web", 100, 100, 0, false)}, ""},
		// Deux formats dans le même journal (mailcow) : machine nommée.
		"site mixte": {[]siteTW{site("mail", 100, 20, 0, false), site("proxy", 100, 100, 0, false)},
			"Durée connue pour 60,0 % des requêtes. Journal sans durée sur : mail."},
		"agents mirador": {[]siteTW{site("proxy", 100, 60, 0, false)}, ""},
		"WebSocket":      {[]siteTW{site("proxy", 100, 20, 80, false)}, ""},
	} {
		if v := sansDureesTW(q, c.l); v != c.v {
			t.Errorf("%s : %q", nom, v)
		}
	}
}

// Sur 24 h et 7 jours, « req/min » à côté de l'heure était 600 ou 3 600 fois
// trop grand (nombre par pas pris pour un nombre par seconde).
func TestNombreLonguePeriode(t *testing.T) {
	b := nouveauBanc(t)
	n := func(k int) float64 { return float64(k) } // une requête par relevé
	etq := func(nom string, plus ...string) []string {
		return append([]string{"__name__", nom, "instance", "web", "site", "s", "serveur", "nginx"}, plus...)
	}
	b.metriquesSimulees(t, []serieTest{
		{etq("mirador_web_requetes_total", "classe", "2xx"), n},
		{etq("mirador_web_duree_secondes_bucket", "le", "2.5"), n}, {etq("mirador_web_duree_secondes_bucket", "le", "+Inf"), n},
	})
	p := periodeDeTW("24h")
	p.Pas = time.Minute // la base simulée ne couvre que peu de temps
	fin := b.h.maintenant().Truncate(p.Pas)
	debut := fin.Add(-10 * time.Minute)
	m := &mesuresLuesTW{}
	b.c.lireParPasTW(context.Background(), m, p, "{}", debut, fin)
	if m.err != nil {
		t.Fatal(m.err)
	}
	grille := grilleTW(debut, fin, p.Pas)
	j := jsonLatenceTW(&req{l: i18n.FR}, grille, latenceTW(m.seauxCourbe), m.req)
	k := len(grille) - 1
	if j.Total[k] <= 0 || math.Abs(j.Nb[k]-j.Total[k]) > 0.11 {
		t.Errorf("mesurées %v, en tout %v", j.Nb, j.Total)
	}
}
