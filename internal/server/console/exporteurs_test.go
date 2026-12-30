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

// Exporteurs Prometheus dans l'interface (SPEC § 178) : ajout, jeton
// chiffré jamais réaffiché ni audité en clair, gardé à la modification si
// l'adresse ne change pas, collecteur trop ancien refusé, retrait.
func TestExporteursInterface(t *testing.T) {
	const jeton = "jeton-exporteur-de-test-0123456789" // #nosec G101 -- faux jeton de test
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/machines")
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, capacites) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 'collecteur,sondes'),
		('nas', 'approuvee', 'agent', 1, '')`); err != nil {
		t.Fatal(err)
	}
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idE, _ := flotte.IDMachine(ctx, b.c.db, "nas")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idE, "admin", time.Now())
	b.h.avancer(31 * time.Second)
	f := url.Values{"csrf": {csrf}, "action": {"prom"}, "machine": {"nas"}, "nom": {"node"},
		"adresse": {"https://192.168.1.20:9100/metrics"}, "jeton": {jeton}, "intervalle": {"30s"},
		"garder": {"node_(cpu|memory)_.*"}, "code": {b.code(secret)}}
	// Collecteur qui n'annonce pas « prom » : refusé, carte prévenue.
	b.post(c, "/machines/collecteur-lan", f)
	if doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"prom"`) {
		t.Fatalf("exporteur posé sur un ancien collecteur : %s", doc)
	}
	_, corps, _ := b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(corps, `id="exporteurs"`) || !strings.Contains(corps, "ne connaît pas encore les exporteurs") {
		t.Error("carte des exporteurs absente ou collecteur trop ancien non signalé")
	}
	_, _ = b.c.db.Exec(`UPDATE machines SET capacites = 'collecteur,sondes,prom' WHERE id = ?`, idC)
	f.Del("code")
	b.post(c, "/machines/collecteur-lan", f)
	doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC)
	if !strings.Contains(string(doc), `"adresse":"https://192.168.1.20:9100/metrics"`) || strings.Contains(string(doc), jeton) ||
		!strings.Contains(string(doc), `"jeton":"chiffre:v1:`) {
		t.Fatalf("exporteur en base : %s", doc)
	}
	var n int
	_ = b.c.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'config_agent' AND apres LIKE '%"prom"%' AND apres NOT LIKE '%chiffre:v1:%' AND apres NOT LIKE '%jeton-exporteur%'`).Scan(&n)
	if n == 0 {
		t.Error("enregistrement non audité, ou jeton dans l'audit")
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(sansNoms(corps), "<b>nas</b> · node · <code>https://192.168.1.20:9100/metrics</code>") || strings.Contains(corps, jeton) ||
		strings.Contains(corps, "chiffre:v1:") {
		t.Error("page : exporteur absent ou jeton affiché")
	}
	// Second exporteur sur le même équipement, sans jeton, en http.
	f2 := url.Values{"csrf": {csrf}, "action": {"prom"}, "machine": {"nas"}, "nom": {"app"}, "adresse": {"http://192.168.1.20:8080/metrics"}}
	b.post(c, "/machines/collecteur-lan", f2)
	// Modification sans jeton, même adresse : l'ancien est gardé.
	f.Set("jeton", "")
	f.Set("intervalle", "2m")
	b.post(c, "/machines/collecteur-lan", f)
	cfg, _ := flotte.ConfigEffective(ctx, b.c.db, idC)
	if es := cfg.Collecteur.Exporteurs; len(es) != 2 || time.Duration(es[0].Intervalle) != 2*time.Minute ||
		!strings.HasPrefix(es[0].Jeton, "chiffre:v1:") || es[1].Nom != "app" {
		t.Fatalf("modification sans jeton : %+v", es)
	}
	// Adresse changée sans ressaisir le jeton : refusé.
	f.Set("adresse", "https://nas.lan:9100/metrics")
	b.post(c, "/machines/collecteur-lan", f)
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.Exporteurs[0].Adresse != "https://192.168.1.20:9100/metrics" {
		t.Fatalf("adresse changée avec l'ancien jeton : %+v", cfg.Collecteur.Exporteurs[0])
	}
	// … sauf « sans jeton » coché : jeton retiré.
	f.Set("sans_jeton", "1")
	b.post(c, "/machines/collecteur-lan", f)
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.Exporteurs[0].Adresse != "https://nas.lan:9100/metrics" ||
		cfg.Collecteur.Exporteurs[0].Jeton != "" {
		t.Fatalf("« sans jeton » : %+v", cfg.Collecteur.Exporteurs[0])
	}
	// Adresse publique, nom réservé : refusés, jeton jamais recopié.
	f.Del("sans_jeton")
	f.Set("adresse", "https://8.8.8.8/metrics")
	f.Set("jeton", "autre-jeton-secret-a-ne-pas-afficher")
	b.post(c, "/machines/collecteur-lan", f)
	f3 := url.Values{"csrf": {csrf}, "action": {"prom"}, "machine": {"nas"}, "nom": {"snmp"}, "adresse": {"http://192.168.1.20:9116/metrics"}}
	b.post(c, "/machines/collecteur-lan", f3)
	cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC)
	if es := cfg.Collecteur.Exporteurs; len(es) != 2 || es[0].Adresse != "https://nas.lan:9100/metrics" {
		t.Fatalf("adresse publique ou nom réservé acceptés : %+v", es)
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	if strings.Contains(corps, "autre-jeton-secret") || strings.Contains(corps, jeton) {
		t.Error("jeton recopié sur la page")
	}
	// Retrait de l'un, puis de l'autre : clé retirée.
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"prom_retirer"}, "machine": {"nas"}, "nom": {"node"}})
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); len(cfg.Collecteur.Exporteurs) != 1 || cfg.Collecteur.Exporteurs[0].Nom != "app" {
		t.Fatalf("retrait : %+v", cfg.Collecteur.Exporteurs)
	}
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"prom_retirer"}, "machine": {"nas"}, "nom": {"app"}})
	if doc, _, _ = flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"prom"`) {
		t.Fatalf("clé prom restée : %s", doc)
	}
}

// Motifs propres aux exporteurs, et repli sur ceux de Leazone ; tous traduits.
func TestTexteMotifExporteur(t *testing.T) {
	if s := texteMotifExporteur(map[string]float64{"jeton": 2, "dns": 1}); !strings.Contains(s, "401") {
		t.Errorf("jeton : %q", s)
	}
	if s := texteMotifExporteur(map[string]float64{"refuse": 1}); !strings.HasPrefix(s, "connexion refusée") {
		t.Errorf("repli : %q", s)
	}
	for m, s := range textesMotifsExporteur {
		if i18n.T(i18n.EN, s) == s {
			t.Errorf("%s : pas traduit en anglais", m)
		}
	}
}
