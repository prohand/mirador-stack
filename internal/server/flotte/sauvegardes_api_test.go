// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Serveurs de sauvegarde (SPEC § 257) : clé retirée pour un collecteur qui
// ne les connaît pas, mot de passe déchiffré pour le collecteur seul,
// serveur d'un équipement détaché retiré.
func TestSauvegardesAPICollecteur(t *testing.T) {
	b := nouveauBanc(t)
	b.f.opt.Cle = []byte("0123456789abcdef0123456789abcdef")
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	_ = CreerEquipement(ctx, b.db, "vbr", idC, "admin", t0)
	_ = CreerEquipement(ctx, b.db, "commserve", idC, "admin", t0)
	mdp, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "motdepassedetest")
	doc := `{"collecteur":{"sauvegardes_api":[{"machine":"vbr","logiciel":"veeam","adresse":"https://192.168.1.40:9419","utilisateur":"lecture","mot_de_passe":"` + mdp +
		`"},{"machine":"commserve","logiciel":"commvault","adresse":"https://192.168.1.41","utilisateur":"lecture","mot_de_passe":"` + mdp + `"}]}}`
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
	lire := func() string { return lireAvec(protocole.CapaciteCollecteur + "," + config.CapaciteSauvegardesAPI) }
	if corps := lireAvec(protocole.CapaciteCollecteur + "," + config.CapaciteVSphere); strings.Contains(corps, `"sauvegardes_api"`) {
		t.Fatalf("serveurs envoyés à un ancien collecteur : %s", corps)
	}
	if corps := lire(); strings.Count(corps, `"mot_de_passe":"motdepassedetest"`) != 2 {
		t.Fatalf("mot de passe non déchiffré : %s", corps)
	}
	idE, _ := IDMachine(ctx, b.db, "commserve")
	if err := DetacherEquipement(ctx, b.db, idE, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if corps := lire(); strings.Contains(corps, `"commserve"`) || !strings.Contains(corps, `"vbr"`) {
		t.Fatalf("serveur d'un équipement détaché envoyé : %s", corps)
	}
}

// NAS Synology (SPEC § 628) : retiré pour un collecteur qui connaît Veeam
// mais pas lui ; clé 2FA déchiffrée pour le collecteur seul.
func TestSynologyCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	b.f.opt.Cle = []byte("0123456789abcdef0123456789abcdef")
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	_ = CreerEquipement(ctx, b.db, "vbr", idC, "admin", t0)
	_ = CreerEquipement(ctx, b.db, "nas", idC, "admin", t0)
	mdp, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "motdepassedetest")
	cle, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ")
	nas := `{"machine":"nas","logiciel":"synology","adresse":"https://192.168.1.7:5001","utilisateur":"mirador","mot_de_passe":"` + mdp + `","cle_2fa":"` + cle + `"}`
	vbr := `{"machine":"vbr","logiciel":"veeam","adresse":"https://192.168.1.40:9419","utilisateur":"lecture","mot_de_passe":"` + mdp + `"}`
	lire := func(liste string, capacites ...string) string {
		t.Helper()
		if err := DefinirConfig(ctx, b.db, "machine:"+itoa(idC), []byte(`{"collecteur":{"sauvegardes_api":[`+liste+`]}}`), "admin", t0); err != nil {
			t.Fatal(err)
		}
		w := b.requete(http.MethodGet, protocole.CheminConfig, tokC, nil, "", protocole.EnteteCapacites,
			strings.Join(append([]string{protocole.CapaciteCollecteur, config.CapaciteSauvegardesAPI}, capacites...), ","))
		if w.Code != http.StatusOK {
			t.Fatalf("configuration : %d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	if corps := lire(nas+","+vbr, config.CapaciteSynology); !strings.Contains(corps, `"cle_2fa":"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"`) || !strings.Contains(corps, `"vbr"`) {
		t.Fatalf("nouveau collecteur : %s", corps)
	}
	if corps := lire(nas + "," + vbr); strings.Contains(corps, "synology") || strings.Contains(corps, "cle_2fa") || !strings.Contains(corps, `"vbr"`) {
		t.Fatalf("ancien collecteur : %s", corps)
	}
	if corps := lire(nas); strings.Contains(corps, `"sauvegardes_api"`) {
		t.Fatalf("liste vide envoyée : %s", corps)
	}
}
