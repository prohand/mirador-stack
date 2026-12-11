// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Découverte des services (SPEC § 197) : clé « decouverte » posée par le
// serveur quand le réglage est coché (IPAM actif ou non), retirée pour un
// collecteur qui ne la connaît pas.
func TestDecouverteCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	lireAvec := func(capacites string) string {
		t.Helper()
		w := b.requete(http.MethodGet, protocole.CheminConfig, tokC, nil, "", protocole.EnteteCapacites, capacites)
		if w.Code != http.StatusOK {
			t.Fatalf("configuration : %d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	recent := protocole.CapaciteCollecteur + "," + config.CapaciteDecouverte
	if c := lireAvec(recent); strings.Contains(c, "decouverte") {
		t.Fatalf("réglage coupé : %s", c)
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('ipam', '{"actif":false,"decouverte":true,"ping_heures":1,"libre_jours":30,"plein_pct":90,"historique_jours":90,"noms_priorite":"unifi"}', 0)`); err != nil {
		t.Fatal(err)
	}
	if c := lireAvec(recent); !strings.Contains(c, `"decouverte":{"intervalle":"24h"}`) {
		t.Errorf("réglage coché : %s", c)
	}
	if c := lireAvec(protocole.CapaciteCollecteur); strings.Contains(c, "decouverte") {
		t.Errorf("collecteur sans la capacité : %s", c)
	}
}
