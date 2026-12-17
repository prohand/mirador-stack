// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/protocole"
)

// Module Sauvegardes décoché (SPEC § 236.9) : « sans_sauvegardes » posé par
// le serveur, seulement pour un agent Windows qui annonce « sauvegardes » ;
// une valeur glissée dans les réglages des agents ne compte pas.
func TestSansSauvegardesSelonModule(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "srv-win", "admin", t0)
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('config_agent:defaut', '{"sans_sauvegardes":true}', 0)`); err != nil {
		t.Fatal(err)
	}
	config := func(capacites string) string {
		return b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, capacites).Body.String()
	}
	if c := config(protocole.CapacitesWindows); strings.Contains(c, "sans_sauvegardes") {
		t.Fatalf("module coché : %s", c)
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('modules', '{"caches":["sauvegardes"]}', 0)`); err != nil {
		t.Fatal(err)
	}
	if c := config(protocole.CapacitesWindows); !strings.Contains(c, `"sans_sauvegardes":true`) {
		t.Errorf("module décoché, agent Windows récent : %s", c)
	}
	// Agent Windows 0.14.0 (sans la capacité) et agent FreeBSD : clé retirée,
	// sinon toute la configuration serait refusée.
	for _, cap := range []string{protocole.CapaciteSurveillance + "," + protocole.CapaciteChecks + "," + protocole.CapaciteVerifier + "," + protocole.CapaciteProxy, protocole.CapacitesFreeBSD} {
		if c := config(cap); strings.Contains(c, "sans_sauvegardes") {
			t.Errorf("agent sans la capacité (%s) : %s", cap, c)
		}
	}
}
