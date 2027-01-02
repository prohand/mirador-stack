// SPDX-License-Identifier: GPL-3.0-or-later

package bmc

import (
	"context"
	"maps"
	"strings"
	"testing"
)

// Deux capteurs n'ont jamais le même nom, et un nom donné par la carte reste.
func TestNomsCapteursUniques(t *testing.T) {
	for _, c := range [][2]string{
		{"Fan,Fan,Fan", "Fan,Fan (2),Fan (3)"}, // comme avant
		{"Fan,Fan,Fan (2)", "Fan,Fan (3),Fan (2)"},
		{"Fan (2),Fan,Fan,Fan (2)", "Fan (2),Fan,Fan (3),Fan (2) (2)"},
		{",,capteur", "capteur,capteur (2),capteur (3)"},
	} {
		var ms []Mesure
		for _, n := range strings.Split(c[0], ",") {
			ms = append(ms, Mesure{Nom: n})
		}
		nomsUniques(ms)
		var out []string
		for _, m := range ms {
			out = append(out, m.Nom)
		}
		if got := strings.Join(out, ","); got != c[1] {
			t.Errorf("%s : %s, attendu %s", c[0], got, c[1])
		}
	}
}

// Châssis secondaire dont les pages manquent (404) : le reste est lu. Toutes
// les pages absentes, ou autre erreur : la lecture échoue toujours.
func TestRedfishChassisSansPages(t *testing.T) {
	avant := maps.Clone(pagesRedfish)
	t.Cleanup(func() { pagesRedfish = avant })
	_, cfg := carteTest(t, "secret", nil)
	lire := func() (*Releve, error) {
		l := NouveauRedfish(cfg)
		defer l.Fermer()
		return l.Lire(context.Background())
	}
	const racine = "/redfish/v1/Chassis"
	pagesRedfish = maps.Clone(avant)
	pagesRedfish[racine] = strings.Replace(avant[racine], `"Members":[`, `"Members":[{"@odata.id":"/redfish/v1/Chassis/Absent"},{"@odata.id":"/redfish/v1/Chassis/Baie"},`, 1)
	pagesRedfish[racine+"/Baie"] = `{"Thermal":{"@odata.id":"/redfish/v1/Chassis/Baie/Thermal"},"Power":{"@odata.id":"/redfish/v1/Chassis/Baie/Power"}}`
	if r, err := lire(); err != nil || len(r.Temperatures) != 2 || len(r.Alimentations) != 2 || r.Firmware == "" {
		t.Errorf("châssis secondaire : %v, %+v", err, r)
	}
	// Page illisible : une vraie panne, toujours signalée.
	pagesRedfish[racine+"/Baie/Thermal"] = "<html>"
	if _, err := lire(); err == nil {
		t.Error("page illisible : pas signalée")
	}
	// Aucune page de capteurs nulle part.
	pagesRedfish = maps.Clone(avant)
	for c := range avant {
		if strings.HasPrefix(c, racine+"/") && strings.Count(c, "/") > 4 {
			delete(pagesRedfish, c)
		}
	}
	if _, err := lire(); err == nil || Motif(err) != "http" {
		t.Errorf("aucun capteur : %v, motif %q", err, Motif(err))
	}
}
