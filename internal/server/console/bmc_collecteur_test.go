// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

// Cartes de gestion dans l'interface (SPEC § 199) : ajout, mot de passe
// chiffré jamais réaffiché, gardé seulement si rien d'important ne
// change, épinglage du certificat vu par le collecteur, retrait ; bloc
// « Matériel » sur la page de l'équipement.
func TestBmcInterface(t *testing.T) {
	const mdp = "motdepasse-carte-de-test" // #nosec G101 -- faux mot de passe de test
	empreinte := strings.Repeat("ab", 32)
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "up", "instance", "r740", "job", "bmc"}, constante(1)},
		{[]string{"__name__", "mirador_bmc_certificat_info", "instance", "r740", "job", "bmc", "empreinte", empreinte}, constante(1)},
		{[]string{"__name__", "mirador_bmc_info", "instance", "r740", "job", "bmc", "protocole", "redfish", "fabricant", "Dell Inc.", "modele", "PowerEdge R740", "firmware", "7.00"}, constante(1)},
		{[]string{"__name__", "mirador_bmc_allume", "instance", "r740", "job", "bmc"}, constante(1)},
		{[]string{"__name__", "mirador_bmc_puissance_watts", "instance", "r740", "job", "bmc"}, constante(182)},
		{[]string{"__name__", "mirador_bmc_sante", "instance", "r740", "job", "bmc", "partie", "systeme"}, constante(1)},
		{[]string{"__name__", "mirador_bmc_temperature_celsius", "instance", "r740", "job", "bmc", "capteur", "CPU1 Temp"}, constante(54)},
		{[]string{"__name__", "mirador_bmc_capteur_sante", "instance", "r740", "job", "bmc", "type", "alimentation", "capteur", "PS2 Status"}, constante(2)},
	})
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/machines")
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, capacites) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 'collecteur,sondes'),
		('r740', 'approuvee', 'agent', 1, '')`); err != nil {
		t.Fatal(err)
	}
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idE, _ := flotte.IDMachine(ctx, b.c.db, "r740")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idE, "admin", time.Now())
	b.h.avancer(31 * time.Second)
	f := url.Values{"csrf": {csrf}, "action": {"bmc"}, "machine": {"r740"}, "protocole": {"redfish"},
		"adresse": {"192.168.1.20"}, "utilisateur": {"lecture"}, "mot_de_passe": {mdp}, "code": {b.code(secret)}}
	// Collecteur qui n'annonce pas « bmc » : refusé, carte prévenue.
	b.post(c, "/machines/collecteur-lan", f)
	if doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"bmc"`) {
		t.Fatalf("carte posée sur un ancien collecteur : %s", doc)
	}
	_, corps, _ := b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(corps, `id="bmc"`) || !strings.Contains(corps, "ne connaît pas encore les cartes de gestion") {
		t.Error("carte absente ou collecteur trop ancien non signalé")
	}
	_, _ = b.c.db.Exec(`UPDATE machines SET capacites = 'collecteur,sondes,bmc' WHERE id = ?`, idC)
	f.Del("code")
	b.post(c, "/machines/collecteur-lan", f)
	doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC)
	if !strings.Contains(string(doc), `"adresse":"https://192.168.1.20"`) || strings.Contains(string(doc), mdp) ||
		!strings.Contains(string(doc), `"mot_de_passe":"chiffre:v1:`) {
		t.Fatalf("carte en base : %s", doc)
	}
	var n int
	_ = b.c.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'config_agent' AND apres LIKE '%"bmc"%' AND apres NOT LIKE '%chiffre:v1:%' AND apres NOT LIKE '%motdepasse-carte%'`).Scan(&n)
	if n == 0 {
		t.Error("enregistrement non audité, ou mot de passe dans l'audit")
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(corps, "<code>https://192.168.1.20</code>") || strings.Contains(corps, mdp) || strings.Contains(corps, "chiffre:v1:") ||
		!strings.Contains(corps, "Certificat non vérifié") || !strings.Contains(corps, "Épingler ce certificat") {
		t.Error("page : carte absente, mot de passe affiché ou épinglage non proposé")
	}
	// Modification sans mot de passe, même adresse : l'ancien est gardé.
	f.Set("mot_de_passe", "")
	f.Set("intervalle", "5m")
	b.post(c, "/machines/collecteur-lan", f)
	cfg, _ := flotte.ConfigEffective(ctx, b.c.db, idC)
	if bs := cfg.Collecteur.Bmc; len(bs) != 1 || time.Duration(bs[0].Intervalle) != 5*time.Minute || !strings.HasPrefix(bs[0].MotDePasse, "chiffre:v1:") {
		t.Fatalf("modification sans mot de passe : %+v", bs)
	}
	// Adresse changée sans le ressaisir : refusé (le mot de passe n'irait pas ailleurs).
	f.Set("adresse", "https://192.168.1.99")
	b.post(c, "/machines/collecteur-lan", f)
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.Bmc[0].Adresse != "https://192.168.1.20" {
		t.Fatalf("adresse changée avec l'ancien mot de passe : %+v", cfg.Collecteur.Bmc[0])
	}
	// Adresse publique : refusée, mot de passe jamais recopié.
	f.Set("adresse", "https://8.8.8.8")
	f.Set("mot_de_passe", "autre-secret-a-ne-pas-afficher")
	_, corps, _ = b.post(c, "/machines/collecteur-lan", f)
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.Bmc[0].Adresse != "https://192.168.1.20" || strings.Contains(corps, "autre-secret") {
		t.Fatalf("adresse publique acceptée ou mot de passe recopié : %+v", cfg.Collecteur.Bmc[0])
	}
	// Épingler : l'empreinte vient des métriques, pas du formulaire.
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"bmc_epingler"}, "machine": {"r740"}, "empreinte": {strings.Repeat("0", 64)}})
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.Bmc[0].Empreinte != empreinte {
		t.Fatalf("épinglage : %q", cfg.Collecteur.Bmc[0].Empreinte)
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(corps, "Certificat épinglé") {
		t.Error("épinglage non affiché")
	}
	// Bloc « Matériel » sur la page de l'équipement.
	_, corps, _ = b.get(c, "/machines/r740")
	for _, attendu := range []string{`id="materiel"`, "PowerEdge R740", "182 W", "CPU1 Temp", "PS2 Status", "sous tension"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("bloc Matériel : %q absent", attendu)
		}
	}
	// Retrait : clé retirée.
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"bmc_retirer"}, "machine": {"r740"}})
	if doc, _, _ = flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"bmc"`) {
		t.Fatalf("clé bmc restée : %s", doc)
	}
}

// Motifs d'échec des cartes : tous traduits.
func TestTextesMotifsBmc(t *testing.T) {
	for m, s := range textesMotifsBmc {
		if i18n.T(i18n.EN, s) == s {
			t.Errorf("%s : pas traduit en anglais", m)
		}
	}
}
