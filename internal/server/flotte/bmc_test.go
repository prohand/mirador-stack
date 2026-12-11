// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Cartes de gestion (SPEC § 199) : clé retirée pour un collecteur qui ne
// les connaît pas, mot de passe déchiffré pour le collecteur seul, carte
// d'un équipement détaché retirée.
func TestBmcCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	b.f.opt.Cle = []byte("0123456789abcdef0123456789abcdef")
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	_ = CreerEquipement(ctx, b.db, "r740", idC, "admin", t0)
	_ = CreerEquipement(ctx, b.db, "dl380", idC, "admin", t0)
	mdp, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "motdepassedetest")
	doc := `{"collecteur":{"bmc":[{"machine":"r740","protocole":"redfish","adresse":"https://192.168.1.20","utilisateur":"lecture","mot_de_passe":"` + mdp +
		`"},{"machine":"dl380","protocole":"ipmi","adresse":"192.168.1.21","utilisateur":"lecture","mot_de_passe":"` + mdp + `"}]}}`
	if err := DefinirConfig(ctx, b.db, "machine:"+itoa(idC), []byte(doc), "admin", t0); err != nil {
		t.Fatal(err)
	}
	enBase, _, _ := ConfigMachine(ctx, b.db, idC)
	if strings.Contains(string(enBase), "motdepassedetest") {
		t.Fatal("mot de passe en clair en base")
	}
	lireAvec := func(capacites string) string {
		t.Helper()
		w := b.requete(http.MethodGet, protocole.CheminConfig, tokC, nil, "", protocole.EnteteCapacites, capacites)
		if w.Code != http.StatusOK {
			t.Fatalf("configuration : %d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	lire := func() string { return lireAvec(protocole.CapaciteCollecteur + "," + config.CapaciteBmc) }
	if corps := lireAvec(protocole.CapaciteCollecteur); strings.Contains(corps, `"bmc"`) {
		t.Fatalf("cartes envoyées à un ancien collecteur : %s", corps)
	}
	corps := lire()
	if strings.Count(corps, `"mot_de_passe":"motdepassedetest"`) != 2 {
		t.Fatalf("mot de passe non déchiffré : %s", corps)
	}
	idE, _ := IDMachine(ctx, b.db, "dl380")
	if err := DetacherEquipement(ctx, b.db, idE, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if corps := lire(); strings.Contains(corps, `"dl380"`) || !strings.Contains(corps, `"r740"`) {
		t.Fatalf("carte d'un équipement détaché envoyée : %s", corps)
	}
}
