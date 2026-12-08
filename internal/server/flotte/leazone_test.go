// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strings"
	"testing"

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
	lire := func() string {
		t.Helper()
		w := b.requete(http.MethodGet, protocole.CheminConfig, tokC, nil, "", protocole.EnteteCapacites, protocole.CapaciteCollecteur)
		if w.Code != http.StatusOK {
			t.Fatalf("configuration : %d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	if corps := lire(); !strings.Contains(corps, `"jeton":"lz_abcdefgh_jetondetest0123456789"`) {
		t.Fatalf("jeton non déchiffré pour le collecteur : %s", corps)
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
