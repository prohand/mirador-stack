// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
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
	for _, attendu := range []string{"<code>https://192.168.1.40:9419</code>", "Veeam Backup &amp; Replication", "12.2.0.334", "2 tâches", "Retenir ce certificat"} {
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

// NAS Synology (SPEC § 628) : collecteur trop ancien refusé, port 5001
// ajouté, clé 2FA chiffrée, gardée ou retirée comme le mot de passe, causes
// propres à DSM, tâches des deux outils dans la page Sauvegardes.
func TestSynologyInterface(t *testing.T) {
	const mdp, cle = "motdepasse-nas-de-test", "gezd gnbv gy3t qojq gezd gnbv gy3t qojq" // #nosec G101 -- clé d'exemple de la RFC 6238
	b := nouveauBanc(t)
	fin := float64(b.h.maintenant().Add(-2 * time.Hour).Unix())
	s := func(v float64, nom string, etq ...string) serieTest {
		return serieTest{append([]string{"__name__", nom, "instance", "nas", "job", "sauvegardes_api", "logiciel", "synology"}, etq...), constante(v)}
	}
	hb, ab := []string{"source", "hyperbackup", "tache", "Photos"}, []string{"source", "activebackup", "tache", "Serveurs"}
	b.metriquesSimulees(t, []serieTest{s(0, "up"), s(fin, "mirador_releve_erreur", "motif", "droits"), s(2, "mirador_sauvapi_travaux"),
		s(fin, "mirador_tache_fin_timestamp_seconds", hb...), s(fin-60, "mirador_tache_debut_timestamp_seconds", hb...), s(0, "mirador_tache_code", hb...),
		s(1, "mirador_tache_resume", append([]string{"rang", "1", "nom", "Versions gardées", "valeur", "12"}, hb...)...),
		s(fin, "mirador_tache_fin_timestamp_seconds", ab...), s(fin-60, "mirador_tache_debut_timestamp_seconds", ab...), s(2, "mirador_tache_code", ab...),
		s(1, "mirador_tache_message", append([]string{"message", "Faite en partie : des données manquent"}, ab...)...)})
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/machines")
	b.executer(t, `INSERT INTO machines(nom, statut, type, cree_le, capacites) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 'collecteur,sondes,sauvegardes_api'),
		('nas', 'approuvee', 'equipement', 1, '')`)
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idE, _ := flotte.IDMachine(ctx, b.c.db, "nas")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idE, "admin", time.Now())
	b.h.avancer(31 * time.Second)
	f := url.Values{"csrf": {csrf}, "action": {"sauvapi"}, "machine": {"nas"}, "logiciel": {"synology"},
		"adresse": {"192.168.1.7"}, "utilisateur": {"mirador"}, "mot_de_passe": {mdp}, "cle_2fa": {cle}, "code": {b.code(secret)}}
	doc := func() string { x, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC); return string(x) }
	lu := func() config.SauvegardeAPI {
		t.Helper()
		cfg, _ := flotte.ConfigEffective(ctx, b.c.db, idC)
		if len(cfg.Collecteur.SauvegardesAPI) != 1 {
			t.Fatalf("serveurs : %+v", cfg.Collecteur.SauvegardesAPI)
		}
		return cfg.Collecteur.SauvegardesAPI[0]
	}
	// Collecteur qui connaît Veeam mais pas Synology : refusé, pas proposé.
	b.post(c, "/machines/collecteur-lan", f)
	_, corps, _ := b.get(c, "/machines/collecteur-lan")
	if strings.Contains(doc(), "synology") || strings.Contains(corps, `value="synology"`) || strings.Contains(corps, `name="cle_2fa"`) {
		t.Fatal("Synology proposé à un ancien collecteur")
	}
	b.executer(t, `UPDATE machines SET capacites = 'collecteur,sondes,sauvegardes_api,sauv-synology' WHERE nom = 'collecteur-lan'`)
	f.Del("code")
	// Clé illisible : refusée.
	f.Set("cle_2fa", "pas une cle 2FA !")
	b.post(c, "/machines/collecteur-lan", f)
	if strings.Contains(doc(), "synology") {
		t.Fatal("clé 2FA illisible acceptée")
	}
	f.Set("cle_2fa", cle)
	b.post(c, "/machines/collecteur-lan", f)
	d := doc()
	if x := lu(); x.Adresse != "https://192.168.1.7:5001" || !strings.HasPrefix(x.Cle2FA, "chiffre:v1:") || !strings.HasPrefix(x.MotDePasse, "chiffre:v1:") ||
		strings.Contains(d, mdp) || strings.Contains(strings.ToUpper(d), "GEZD") {
		t.Fatalf("en base : %s", d)
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	pageContient(t, corps, []string{"https://192.168.1.7:5001", "Synology", "groupe « administrators »", "sans clé 2FA"}, []string{"chiffre:v1:", mdp, "Backup Viewer » ; Commvault"})
	// Champs vides : mot de passe et clé gardés.
	avant := lu().Cle2FA
	f.Set("mot_de_passe", "")
	f.Set("cle_2fa", "")
	f.Set("intervalle", "10m")
	b.post(c, "/machines/collecteur-lan", f)
	if x := lu(); x.Cle2FA != avant || x.Intervalle != config.Duree(10*time.Minute) {
		t.Fatalf("clé perdue : %+v", x)
	}
	// Autre adresse : jamais avec l'ancienne clé.
	f.Set("adresse", "192.168.1.99")
	f.Set("mot_de_passe", mdp)
	b.post(c, "/machines/collecteur-lan", f)
	if x := lu(); x.Adresse != "https://192.168.1.7:5001" {
		t.Fatalf("ancienne clé envoyée à une autre adresse : %+v", x)
	}
	f.Set("sans_cle_2fa", "1")
	b.post(c, "/machines/collecteur-lan", f)
	if x := lu(); x.Adresse != "https://192.168.1.99:5001" || x.Cle2FA != "" {
		t.Fatalf("clé pas retirée : %+v", x)
	}
	// Journal d'audit et export : aucun secret, même chiffré.
	var audit string
	_ = b.c.db.QueryRow(`SELECT group_concat(coalesce(avant, '') || coalesce(apres, '')) FROM audit`).Scan(&audit)
	if strings.Contains(audit, "chiffre:v1:") || strings.Contains(audit, mdp) || strings.Contains(audit, "GEZD") {
		t.Error("secret dans l'audit")
	}
	_, corps, _ = b.get(c, "/backups")
	pageContient(t, corps, []string{"Photos", "Hyper Backup", "Serveurs", "Active Backup"}, nil)
	_, corps, _ = b.get(c, "/integrations")
	pageContient(t, corps, []string{"Synology (Hyper Backup, Active Backup)"}, nil)
	if x := messageTacheL(i18n.EN, "activebackup", "Faite en partie : des données manquent"); x != "Partly done: some data is missing" {
		t.Error(x)
	}
}
