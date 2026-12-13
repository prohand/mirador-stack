// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Hôtes VMware (SPEC § 214.8) : clé retirée pour un collecteur qui ne les
// connaît pas, mot de passe déchiffré pour le collecteur seul, hôte d'un
// équipement détaché retiré.
func TestVSphereCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	b.f.opt.Cle = []byte("0123456789abcdef0123456789abcdef")
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	_ = CreerEquipement(ctx, b.db, "esxi-1", idC, "admin", t0)
	_ = CreerEquipement(ctx, b.db, "esxi-2", idC, "admin", t0)
	mdp, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "motdepassedetest")
	doc := `{"collecteur":{"vsphere":[{"machine":"esxi-1","adresse":"https://192.168.1.30","utilisateur":"lecture","mot_de_passe":"` + mdp +
		`"},{"machine":"esxi-2","adresse":"https://192.168.1.31","utilisateur":"lecture","mot_de_passe":"` + mdp + `"}]}}`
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
	lire := func() string { return lireAvec(protocole.CapaciteCollecteur + "," + config.CapaciteVSphere) }
	if corps := lireAvec(protocole.CapaciteCollecteur + "," + config.CapaciteBmc); strings.Contains(corps, `"vsphere"`) {
		t.Fatalf("hôtes VMware envoyés à un ancien collecteur : %s", corps)
	}
	if corps := lire(); strings.Count(corps, `"mot_de_passe":"motdepassedetest"`) != 2 {
		t.Fatalf("mot de passe non déchiffré : %s", corps)
	}
	idE, _ := IDMachine(ctx, b.db, "esxi-2")
	if err := DetacherEquipement(ctx, b.db, idE, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if corps := lire(); strings.Contains(corps, `"esxi-2"`) || !strings.Contains(corps, `"esxi-1"`) {
		t.Fatalf("hôte d'un équipement détaché envoyé : %s", corps)
	}
}
