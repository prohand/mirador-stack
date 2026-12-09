// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Exporteurs Prometheus (SPEC § 178) : clé retirée pour un collecteur qui
// ne les connaît pas, jeton déchiffré pour le collecteur seul, exporteur
// d'un équipement détaché retiré.
func TestExporteursCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	b.f.opt.Cle = []byte("0123456789abcdef0123456789abcdef")
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	_ = CreerEquipement(ctx, b.db, "nas", idC, "admin", t0)
	_ = CreerEquipement(ctx, b.db, "onduleur", idC, "admin", t0)
	jeton, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "jetondetest0123456789")
	doc := `{"collecteur":{"prom":[{"machine":"nas","adresse":"https://192.168.1.20:9100/metrics","nom":"node","jeton":"` + jeton +
		`"},{"machine":"onduleur","adresse":"http://192.168.1.21:9199/metrics","nom":"nut"}]}}`
	if err := DefinirConfig(ctx, b.db, "machine:"+itoa(idC), []byte(doc), "admin", t0); err != nil {
		t.Fatal(err)
	}
	enBase, _, _ := ConfigMachine(ctx, b.db, idC)
	if strings.Contains(string(enBase), "jetondetest") {
		t.Fatal("jeton en clair en base")
	}
	lireAvec := func(capacites string) string {
		t.Helper()
		w := b.requete(http.MethodGet, protocole.CheminConfig, tokC, nil, "", protocole.EnteteCapacites, capacites)
		if w.Code != http.StatusOK {
			t.Fatalf("configuration : %d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	lire := func() string { return lireAvec(protocole.CapaciteCollecteur + "," + config.CapaciteExporteurs) }
	if corps := lireAvec(protocole.CapaciteCollecteur); strings.Contains(corps, `"prom"`) {
		t.Fatalf("exporteurs envoyés à un ancien collecteur : %s", corps)
	}
	corps := lire()
	if !strings.Contains(corps, `"jeton":"jetondetest0123456789"`) || !strings.Contains(corps, `"nom":"nut"`) {
		t.Fatalf("jeton non déchiffré ou exporteur absent : %s", corps)
	}
	idE, _ := IDMachine(ctx, b.db, "onduleur")
	if err := DetacherEquipement(ctx, b.db, idE, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if corps := lire(); strings.Contains(corps, `"nut"`) || !strings.Contains(corps, `"node"`) {
		t.Fatalf("exporteur d'un équipement détaché envoyé : %s", corps)
	}
}
