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

// Serveurs de sauvegarde dans l'interface (SPEC § 257) : ajout (port 9419
// ajouté pour Veeam), mot de passe chiffré jamais réaffiché, épinglage,
// travaux dans la page Sauvegardes, dépôt dans « Stockage », cartes de la
// page Intégrations, retrait.
func TestSauvegardesAPIInterface(t *testing.T) {
	const mdp = "motdepasse-veeam-de-test" // #nosec G101 -- faux mot de passe de test
	empreinte := strings.Repeat("ef", 32)
	b := nouveauBanc(t)
	fin := float64(b.h.maintenant().Add(-2 * time.Hour).Unix())
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "up", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam"}, constante(1)},
		{[]string{"__name__", "mirador_sauvapi_certificat_info", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam", "empreinte", empreinte}, constante(1)},
		{[]string{"__name__", "mirador_sauvapi_info", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam", "version", "12.2.0.334"}, constante(1)},
		{[]string{"__name__", "mirador_sauvapi_travaux", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam"}, constante(2)},
		{[]string{"__name__", "mirador_tache_fin_timestamp_seconds", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam", "source", "veeam", "tache", "Sauvegarde VM prod"}, constante(fin)},
		{[]string{"__name__", "mirador_tache_debut_timestamp_seconds", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam", "source", "veeam", "tache", "Sauvegarde VM prod"}, constante(fin - 600)},
		{[]string{"__name__", "mirador_tache_code", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam", "source", "veeam", "tache", "Sauvegarde VM prod"}, constante(1)},
		{[]string{"__name__", "mirador_depot_octets", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam", "depot", "Depot NAS", "type", "total"}, constante(2 << 40)},
		{[]string{"__name__", "mirador_depot_octets", "instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam", "depot", "Depot NAS", "type", "libre"}, constante(1 << 40)},
	})
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/machines")
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, capacites) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 'collecteur,sondes'),
		('vbr', 'approuvee', 'equipement', 1, '')`); err != nil {
		t.Fatal(err)
	}
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idE, _ := flotte.IDMachine(ctx, b.c.db, "vbr")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idE, "admin", time.Now())
	b.h.avancer(31 * time.Second)
	f := url.Values{"csrf": {csrf}, "action": {"sauvapi"}, "machine": {"vbr"}, "logiciel": {"veeam"},
		"adresse": {"192.168.1.40"}, "utilisateur": {`LAB\lecture`}, "mot_de_passe": {mdp}, "code": {b.code(secret)}}
	// Collecteur qui n'annonce pas « sauvegardes_api » : refusé, carte prévenue.
	b.post(c, "/machines/collecteur-lan", f)
	if doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"sauvegardes_api"`) {
		t.Fatalf("serveur posé sur un ancien collecteur : %s", doc)
	}
	_, corps, _ := b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(corps, `id="sauvapi"`) || !strings.Contains(corps, "ne connaît pas encore les serveurs de sauvegarde") {
		t.Error("carte absente ou collecteur trop ancien non signalé")
	}
	_, _ = b.c.db.Exec(`UPDATE machines SET capacites = 'collecteur,sondes,sauvegardes_api' WHERE id = ?`, idC)
	f.Del("code")
	// Logiciel inconnu : refusé.
	f.Set("logiciel", "bacula")
	b.post(c, "/machines/collecteur-lan", f)
	if doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"sauvegardes_api"`) {
		t.Fatalf("logiciel inconnu accepté : %s", doc)
	}
	f.Set("logiciel", "veeam")
	b.post(c, "/machines/collecteur-lan", f)
	doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC)
	if !strings.Contains(string(doc), `"adresse":"https://192.168.1.40:9419"`) || strings.Contains(string(doc), mdp) ||
		!strings.Contains(string(doc), `"mot_de_passe":"chiffre:v1:`) {
		t.Fatalf("serveur en base : %s", doc)
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	for _, attendu := range []string{"<code>https://192.168.1.40:9419</code>", "Veeam Backup &amp; Replication", "12.2.0.334", "2 tâches", "Épingler ce certificat"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	if strings.Contains(corps, mdp) || strings.Contains(corps, "chiffre:v1:") {
		t.Error("mot de passe affiché")
	}
	// Adresse changée sans ressaisir le mot de passe : refusé.
	f.Set("mot_de_passe", "")
	f.Set("adresse", "https://192.168.1.99:9419")
	b.post(c, "/machines/collecteur-lan", f)
	cfg, _ := flotte.ConfigEffective(ctx, b.c.db, idC)
	if s := cfg.Collecteur.SauvegardesAPI; len(s) != 1 || s[0].Adresse != "https://192.168.1.40:9419" {
		t.Fatalf("adresse changée avec l'ancien mot de passe : %+v", s)
	}
	// Épingler : l'empreinte vient des métriques.
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"sauvapi_epingler"}, "machine": {"vbr"}, "logiciel": {"veeam"}})
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.SauvegardesAPI[0].Empreinte != empreinte {
		t.Fatalf("épinglage : %q", cfg.Collecteur.SauvegardesAPI[0].Empreinte)
	}
	// Page Sauvegardes : le travail (en échec) et le dépôt.
	_, corps, _ = b.get(c, "/backups")
	for _, attendu := range []string{"Sauvegarde VM prod", "Depot NAS", "Veeam Backup &amp; Replication"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Sauvegardes : %q absent", attendu)
		}
	}
	// Page Intégrations : carte Veeam B&R, carte Commvault vide.
	_, corps, _ = b.get(c, "/integrations")
	if !strings.Contains(corps, "Veeam Backup &amp; Replication") || !strings.Contains(corps, "Commvault") || !strings.Contains(corps, "#sauvapi") {
		t.Errorf("cartes Intégrations absentes :\n%s", extrait(corps, "Sauvegardes"))
	}
	// Retrait : clé retirée.
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"sauvapi_retirer"}, "machine": {"vbr"}, "logiciel": {"veeam"}})
	if doc, _, _ = flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"sauvegardes_api"`) {
		t.Fatalf("clé restée : %s", doc)
	}
}

// Motifs d'échec : tous traduits.
func TestTextesMotifsSauvAPI(t *testing.T) {
	for m, s := range textesMotifsSauvAPI {
		if i18n.T(i18n.EN, s) == s {
			t.Errorf("%s : pas traduit en anglais", m)
		}
	}
}
