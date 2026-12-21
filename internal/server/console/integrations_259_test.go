// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/entrants"
)

// Cartes cachées par compte (SPEC § 259.4) : ce qu'un administrateur cache
// ne change rien pour un autre.
func TestCartesCacheesParCompte(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	c, secret := b.premierAdmin("admin", mdpAdmin)
	b.compteAvec2FA(c, secret, "paul", "admin", "une autre longue phrase de passe")
	b.post(c, "/integrations", url.Values{"csrf": {b.csrf(c, "/integrations")}, "action": {"masquer"}, "cle": {"canal-ntfy"}})
	if m := b.c.integrationsMasquees(ctx, idCompte(t, b, "admin")); !m["canal-ntfy"] {
		t.Error("carte pas cachée pour admin")
	}
	if m := b.c.integrationsMasquees(ctx, idCompte(t, b, "paul")); len(m) != 0 {
		t.Errorf("carte cachée aussi pour paul : %v", m)
	}
	// Liste trop longue refusée (8 Kio au plus).
	if err := auth.DefinirIntegrationsCachees(ctx, b.db, idCompte(t, b, "paul"), strings.Repeat("x", 9000)); err == nil {
		t.Error("liste de 9 000 octets acceptée")
	}
	// Tout remontrer : la colonne revient vide.
	b.post(c, "/integrations", url.Values{"csrf": {b.csrf(c, "/integrations")}, "action": {"tout_montrer"}})
	if s, _ := auth.IntegrationsCachees(ctx, b.db, idCompte(t, b, "admin")); s != "" {
		t.Errorf("après « tout remontrer » : %q", s)
	}
}

// Bouton « Tester » (SPEC § 259.2) : canal → message d'essai demandé ;
// webhook entrant → fausse alerte qui se ferme seule ; webhook coupé ou
// carte inconnue refusés ; chaque essai réussi est audité.
func TestTesterIntegration(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	c, _ := b.premierAdmin("admin", mdpAdmin)
	tester := func(cle string) {
		b.post(c, "/integrations", url.Values{"csrf": {b.csrf(c, "/integrations")}, "action": {"tester"}, "cle": {cle}})
	}

	tester("canal-ntfy")
	var n int
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM tests_canaux WHERE canal = 'ntfy'`).Scan(&n)
	if n != 1 || b.nbAudit("integration_testee") != 1 {
		t.Errorf("canal : %d essai(s), %d audit(s)", n, b.nbAudit("integration_testee"))
	}

	id, _, err := entrants.Creer(ctx, b.db, entrants.Webhook{Nom: "Uptime", Format: entrants.FormatJSON, Gravite: "warning", Actif: true}, "admin", b.h.maintenant())
	if err != nil {
		t.Fatal(err)
	}
	_, p, _ := b.get(c, "/integrations")
	if !strings.Contains(p, `class="int-tester" data-confirmer=`) {
		t.Error("pas de bouton « Tester » avec confirmation sur la carte du webhook")
	}
	tester("webhook-" + strconv.FormatInt(id, 10))
	var expire int64
	if err := b.db.QueryRow(`SELECT expire_le FROM webhooks_entrants_alertes WHERE webhook_id = ? AND cle = ?`, id, entrants.CleEssai).Scan(&expire); err != nil {
		t.Fatalf("pas de fausse alerte : %v", err)
	}
	if expire <= b.h.maintenant().Unix() {
		t.Error("la fausse alerte n'a pas de fin automatique")
	}

	// Webhook coupé, carte inconnue : rien de plus dans l'audit.
	if _, err := b.db.Exec(`UPDATE webhooks_entrants SET actif = 0 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	_, _ = b.db.Exec(`DELETE FROM webhooks_entrants_alertes`)
	tester("webhook-" + strconv.FormatInt(id, 10))
	tester("agent-1")
	tester("canal-inexistant")
	if b.nbAudit("integration_testee") != 2 {
		t.Errorf("%d audit(s) au lieu de 2", b.nbAudit("integration_testee"))
	}
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM webhooks_entrants_alertes`).Scan(&n)
	if n != 0 {
		t.Error("fausse alerte ouverte sur un webhook coupé")
	}
}

// Suggestions (SPEC § 259.3) : seulement pour une carte à configurer, pas
// cachée ; une ligne par carte ; une sonde mène à la page de la machine.
func TestSuggerer(t *testing.T) {
	cartes := map[string]carteIntegration{
		"proxmox": {Cle: "proxmox", Nom: "Proxmox VE", Etat: "vide", Lien: "/machines/add"},
		"docker":  {Cle: "docker", Nom: "Docker", Etat: "ok"},
		"hyperv":  {Cle: "hyperv", Nom: "Hyper-V", Etat: "vide"},
		"sondes":  {Cle: "sondes", Nom: "Sondes", Etat: "vide", Lien: "/probes"},
	}
	vus := map[int][]string{8006: {"pve1"}, 2375: {"srv"}, 2179: {"hv"}, 443: {"web 1"}, 80: {"autre"}}
	s := suggerer(cartes, map[string]bool{"hyperv": true}, vus)
	var cles []string
	for _, x := range s {
		cles = append(cles, x.Cle)
	}
	if strings.Join(cles, ",") != "proxmox,sondes" {
		t.Fatalf("suggestions : %v", cles)
	}
	if s[1].Lien != "/machines/web%201#sondes" || s[1].Port != 443 {
		t.Errorf("sonde : %+v", s[1])
	}
}

// Page (SPEC § 259.3) : « Repéré sur vos machines » quand un agent voit le
// port de Proxmox ; rien pendant une recherche.
func TestPageSuggestions(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "mirador_port_ecoute", "instance", "pve1", "port", "8006", "adresse", "*", "protocole", "https"}, constante(1)},
	})
	_, p, _ := b.get(c, "/integrations")
	if !strings.Contains(p, "Repéré sur vos machines") || !strings.Contains(p, "vu sur pve1 (port 8006)") {
		t.Error("suggestion Proxmox absente")
	}
	if _, p, _ := b.get(c, "/integrations?q=olvid"); strings.Contains(p, "Repéré sur vos machines") {
		t.Error("suggestion montrée pendant une recherche")
	}
}
