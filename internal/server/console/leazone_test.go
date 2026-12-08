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

// Leazone (DHCP) dans l'interface (SPEC § 163) : jeton chiffré, jamais
// réaffiché, gardé à la modification si l'adresse ne change pas ;
// enregistrement audité sans le jeton ; collecteur trop ancien refusé ;
// retrait.
func TestLeazoneInterface(t *testing.T) {
	const jeton = "lz_abcdefgh_jetondetest0123456789" // #nosec G101 -- faux jeton de test
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/machines")
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, capacites) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 'collecteur,sondes'),
		('dhcpdns01', 'approuvee', 'agent', 1, '')`); err != nil {
		t.Fatal(err)
	}
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idE, _ := flotte.IDMachine(ctx, b.c.db, "dhcpdns01")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idE, "admin", time.Now())
	b.h.avancer(31 * time.Second)
	f := url.Values{"csrf": {csrf}, "action": {"leazone"}, "machine": {"dhcpdns01"}, "adresse": {"https://192.168.1.53/"},
		"jeton": {jeton}, "empreinte": {strings.Repeat("AB:", 31) + "AB"}, "intervalle": {"10m"}, "code": {b.code(secret)}}
	// Collecteur qui n'annonce pas « leazone » : refusé, carte prévenue.
	b.post(c, "/machines/collecteur-lan", f)
	if doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), "leazone") {
		t.Fatalf("leazone posé sur un ancien collecteur : %s", doc)
	}
	_, corps, _ := b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(corps, `id="leazone"`) || !strings.Contains(corps, "ne connaît pas encore Leazone") {
		t.Error("carte Leazone absente ou collecteur trop ancien non signalé")
	}
	_, _ = b.c.db.Exec(`UPDATE machines SET capacites = 'collecteur,sondes,leazone' WHERE id = ?`, idC)
	f.Del("code")
	b.post(c, "/machines/collecteur-lan", f)
	doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC)
	if !strings.Contains(string(doc), `"adresse":"https://192.168.1.53"`) || strings.Contains(string(doc), "jetondetest") ||
		!strings.Contains(string(doc), `"jeton":"chiffre:v1:`) || !strings.Contains(string(doc), `"empreinte":"`+strings.Repeat("ab", 32)+`"`) {
		t.Fatalf("Leazone en base : %s", doc)
	}
	var n int
	_ = b.c.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'config_agent' AND apres LIKE '%leazone%' AND apres NOT LIKE '%chiffre:v1:%' AND apres NOT LIKE '%jetondetest%'`).Scan(&n)
	if n == 0 {
		t.Error("enregistrement non audité, ou jeton dans l'audit")
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(corps, "<b>dhcpdns01</b> · <code>https://192.168.1.53</code>") || strings.Contains(corps, "jetondetest") ||
		strings.Contains(corps, "chiffre:v1:") {
		t.Error("page : relevé Leazone absent ou jeton affiché")
	}
	// Sans jeton, même adresse : l'ancien est gardé.
	f.Set("jeton", "")
	f.Set("intervalle", "15m")
	b.post(c, "/machines/collecteur-lan", f)
	cfg, _ := flotte.ConfigEffective(ctx, b.c.db, idC)
	if l := cfg.Collecteur.Leazone; l == nil || time.Duration(l.Intervalle) != 15*time.Minute || !strings.HasPrefix(l.Jeton, "chiffre:v1:") {
		t.Fatalf("modification sans jeton : %+v", l)
	}
	// Adresse changée sans ressaisir le jeton : refusé.
	f.Set("adresse", "https://dhcp.lan")
	b.post(c, "/machines/collecteur-lan", f)
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.Leazone.Adresse != "https://192.168.1.53" {
		t.Fatalf("adresse changée avec l'ancien jeton : %+v", cfg.Collecteur.Leazone)
	}
	// Jeton d'une autre forme, adresse publique : refusés, jeton jamais
	// recopié sur la page.
	f.Set("adresse", "https://192.168.1.53")
	f.Set("jeton", "pas-un-jeton-leazone-secret")
	b.post(c, "/machines/collecteur-lan", f)
	f.Set("jeton", jeton)
	f.Set("adresse", "https://8.8.8.8")
	b.post(c, "/machines/collecteur-lan", f)
	cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC)
	if cfg.Collecteur.Leazone.Adresse != "https://192.168.1.53" {
		t.Error("adresse publique acceptée")
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	if strings.Contains(corps, "pas-un-jeton-leazone-secret") || strings.Contains(corps, "jetondetest") {
		t.Error("jeton recopié sur la page")
	}
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"leazone_retirer"}})
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur != nil && cfg.Collecteur.Leazone != nil {
		t.Error("relevé Leazone non retiré")
	}
}

// L'intervalle affiché dans le formulaire se relit tel quel (« 5m »),
// pas « 5 min » (texte affiché sur la carte).
func TestLeazoneIntervalleRelu(t *testing.T) {
	for d, attendu := range map[time.Duration]string{5 * time.Minute: "5m", 30 * time.Minute: "30m", 90 * time.Second: "1m30s", 2 * time.Hour: "2h", 90 * time.Minute: "1h30m"} {
		s := dureeSaisie(d)
		if r, err := time.ParseDuration(s); err != nil || r != d || s != attendu {
			t.Errorf("%v → %q (attendu %q) → %v, %v", d, s, attendu, r, err)
		}
	}
}

// Motif le plus récent (valeur = heure de l'échec), phrase traduite ;
// motif inconnu ou absent : renvoi au journal.
func TestTexteMotif(t *testing.T) {
	if s := texteMotif(map[string]float64{"dns": 100, "injoignable": 200}); !strings.HasPrefix(s, "injoignable") {
		t.Errorf("motif le plus récent : %q", s)
	}
	if s := texteMotif(nil); !strings.Contains(s, "journal") {
		t.Errorf("sans motif : %q", s)
	}
	for m, s := range textesMotifs {
		if i18n.T(i18n.EN, s) == s {
			t.Errorf("%s : pas traduit en anglais", m)
		}
	}
}
