// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
)

// SPEC § 167 : assistant de premier démarrage, puis modules affichés.
func TestAssistantEtModules(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	c, _ := b.premierAdmin("admin", "mot de passe solide 123")
	if !assistantFait(ctx, b.db) {
		t.Fatal("« Passer » n'a pas marqué l'assistant comme fait")
	}
	// Une connexion suivante ne repasse plus par l'assistant (vu dans
	// premierAdmin : « / » après « Passer »). L'assistant reste ouvrable.
	code, corps, _ := b.get(c, "/setup")
	if code != http.StatusOK || strings.Contains(corps, `value="passer"`) {
		t.Fatalf("assistant déjà fait : %d (bouton « Passer » attendu absent)", code)
	}
	// Tout le parc par défaut : menu complet.
	if _, accueil, _ := b.get(c, "/"); !strings.Contains(accueil, `href="/containers"`) || !strings.Contains(accueil, `href="/bandwidth"`) {
		t.Fatal("Conteneurs et Bande passante absents du menu par défaut")
	}

	// Enregistrer : anglais, New York, Docker et Bande passante décochés,
	// Olvid gardé, IPAM et modèles automatiques activés.
	v := url.Values{"csrf": {b.csrf(c, "/setup")}, "action": {"enregistrer"}, "langue": {"en"}, "langue_messages": {"en"},
		"fuseau": {"America/New_York"}, "module_snmp": {"1"}, "module_unifi": {"1"}, "module_leazone": {"1"},
		"module_olvid": {"1"}, "module_schema": {"1"}, "ipam": {"1"}, "modeles_auto": {"1"}, "suite": {"notifications"}}
	code, corps, h := b.post(c, "/setup", v)
	if code != http.StatusSeeOther || h.Get("Location") != "/settings/notifications" {
		t.Fatalf("assistant enregistré : %d %s %s", code, h.Get("Location"), corps)
	}
	ri := lireInterface(ctx, b.db)
	if ri.Fuseau != "America/New_York" || ri.LangueMessages != "en" {
		t.Errorf("interface : %+v", ri)
	}
	if rn, err := notif.LireReglages(ctx, b.db); err != nil || rn.Fuseau != "America/New_York" || rn.Langue != "en" {
		t.Errorf("notifications non alignées : %q %q (%v)", rn.Fuseau, rn.Langue, err)
	}
	if m := lireModules(ctx, b.db); strings.Join(m.Caches, ",") != "bande_passante,docker,echeances,energie,sauvegardes" {
		t.Errorf("modules masqués : %v", m.Caches)
	}
	if !modeles.LireAuto(ctx, b.db) {
		t.Error("modèles automatiques non activés")
	}
	if r, _ := ipam.Lire(ctx, b.db); !r.Actif {
		t.Error("IPAM non activé")
	}
	_, accueil, _ := b.get(c, "/")
	if strings.Contains(accueil, `href="/containers"`) || strings.Contains(accueil, `href="/bandwidth"`) || strings.Contains(accueil, `href="/backups"`) {
		t.Error("modules masqués encore dans le menu")
	}
	if !strings.Contains(accueil, `href="/ipam"`) {
		t.Error("IPAM activé mais absent du menu")
	}
	if !strings.Contains(accueil, "Overview") {
		t.Error("langue du compte : la page n'est pas en anglais")
	}
	// Réglages › Interface : Docker, Sauvegardes et Garantie reviennent, le reste ne
	// change pas.
	v = url.Values{"csrf": {b.csrf(c, "/settings/features")}, "action": {"fonctions"}, "module_docker": {"1"}, "module_snmp": {"1"}, "module_unifi": {"1"},
		"module_leazone": {"1"}, "module_olvid": {"1"}, "module_schema": {"1"}, "module_sauvegardes": {"1"}, "module_echeances": {"1"}, "module_energie": {"1"}}
	if code, _, _ := b.post(c, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("modules : %d", code)
	}
	if m := lireModules(ctx, b.db); strings.Join(m.Caches, ",") != "bande_passante" {
		t.Errorf("modules masqués après Réglages : %v", m.Caches)
	}
	if _, accueil, _ := b.get(c, "/"); !strings.Contains(accueil, `href="/containers"`) || !strings.Contains(accueil, `href="/backups"`) {
		t.Error("Docker et Sauvegardes recochés mais absents du menu")
	}
	// Revue du 09/12 (F1) : assistant rejoué, mode administration fermé et
	// sans code : couper les modèles automatiques est refusé (comme dans
	// Règles › Modèles).
	b.post(c, "/admin-mode/exit", url.Values{"csrf": {b.csrf(c, "/account")}})
	v = url.Values{"csrf": {b.csrf(c, "/setup")}, "action": {"enregistrer"}, "langue": {"en"}, "langue_messages": {"en"},
		"fuseau": {"America/New_York"}, "ipam": {"1"}}
	b.post(c, "/setup", v)
	if !modeles.LireAuto(ctx, b.db) {
		t.Error("modèles automatiques coupés par l'assistant sans code 2FA")
	}
	// Une clé inconnue en base est ignorée (version plus récente, base abîmée).
	if err := ecrireReglage(ctx, b.db, cleModules, `{"caches":["inconnu","docker"]}`, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if m := lireModules(ctx, b.db); strings.Join(m.Caches, ",") != "docker" {
		t.Errorf("clé inconnue gardée : %v", m.Caches)
	}
}

// Un compte en lecture seule n'ouvre pas l'assistant ; un admin, tant
// qu'il n'est pas fait.
func TestAssistantAdminSeulement(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	if got := b.c.apresConnexion(ctx, auth.Utilisateur{Role: auth.RoleLecture}); got != "/" {
		t.Errorf("compte lecture : %s", got)
	}
	if got := b.c.apresConnexion(ctx, auth.Utilisateur{Role: auth.RoleAdmin}); got != "/setup" {
		t.Errorf("admin, base neuve : %s", got)
	}
	if err := marquerAssistantFait(ctx, b.db, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if got := b.c.apresConnexion(ctx, auth.Utilisateur{Role: auth.RoleAdmin}); got != "/" {
		t.Errorf("admin, assistant fait : %s", got)
	}
}
