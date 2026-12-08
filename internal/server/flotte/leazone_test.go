// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Leazone (SPEC § 163) : jeton chiffré en base, envoyé en clair au seul
// collecteur ; serveur Leazone d'un équipement détaché retiré de la
// configuration envoyée.
func TestLeazoneCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	b.f.opt.Cle = []byte("0123456789abcdef0123456789abcdef")
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	_ = CreerEquipement(ctx, b.db, "dhcpdns01", idC, "admin", t0)
	jeton, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "lz_abcdefgh_jetondetest0123456789")
	doc := `{"collecteur":{"leazone":{"machine":"dhcpdns01","adresse":"https://192.168.1.53","jeton":"` + jeton + `"}}}`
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
	lire := func() string { return lireAvec(protocole.CapaciteCollecteur + "," + config.CapaciteLeazone) }
	// Collecteur d'avant Leazone : la clé lui est retirée (sinon il
	// refuserait toute sa configuration).
	if corps := lireAvec(protocole.CapaciteCollecteur); strings.Contains(corps, `"leazone"`) {
		t.Fatalf("leazone envoyé à un ancien collecteur : %s", corps)
	}
	if corps := lire(); !strings.Contains(corps, `"jeton":"lz_abcdefgh_jetondetest0123456789"`) {
		t.Fatalf("jeton non déchiffré pour le collecteur : %s", corps)
	}
	// Serveurs de secours (SPEC § 164) : envoyés au collecteur qui les
	// connaît ; retirés pour un collecteur plus ancien (il lit le principal).
	doc = `{"collecteur":{"leazone":{"machine":"dhcpdns01","adresse":"https://192.168.1.53","jeton":"` + jeton +
		`","secours":[{"adresse":"https://192.168.1.54"}]}}}`
	if err := DefinirConfig(ctx, b.db, "machine:"+itoa(idC), []byte(doc), "admin", t0); err != nil {
		t.Fatal(err)
	}
	if corps := lire(); strings.Contains(corps, `"secours"`) || !strings.Contains(corps, `"adresse":"https://192.168.1.53"`) ||
		!strings.Contains(corps, `"jeton":"lz_abcdefgh_jetondetest0123456789"`) {
		t.Fatalf("secours envoyé à un collecteur qui ne les connaît pas : %s", corps)
	}
	if corps := lireAvec(protocole.CapaciteCollecteur + "," + config.CapaciteLeazone + "," + config.CapaciteLeazoneSecours); !strings.Contains(corps, `"secours":[{"adresse":"https://192.168.1.54"}]`) ||
		!strings.Contains(corps, `"jeton":"lz_abcdefgh_jetondetest0123456789"`) {
		t.Fatalf("secours absent : %s", corps)
	}
	// Équipement détaché : la clé leazone n'est plus envoyée.
	idE, _ := IDMachine(ctx, b.db, "dhcpdns01")
	if err := DetacherEquipement(ctx, b.db, idE, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if corps := lire(); strings.Contains(corps, `"leazone"`) {
		t.Fatalf("leazone d'un équipement détaché envoyé : %s", corps)
	}
}
