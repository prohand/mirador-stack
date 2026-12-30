// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/traficweb"
)

// Classements horaires (SPEC § 219, lot 3) : carte de la page, « Masquer
// aussi l'historique », effacement.
func TestTraficWebClassements(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps", "web1")
	b.metriquesSimulees(t, seriesTraficWebTest())
	ctx := context.Background()
	idVps, _ := flotte.IDMachine(ctx, b.c.db, "vps")
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}}
	if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("modules : %d", code)
	}
	// Les deux dernières heures complètes (le test peut tomber sur un
	// changement d'heure).
	fin := b.h.maintenant().Truncate(time.Hour)
	for _, h := range []time.Time{fin.Add(-time.Hour), fin.Add(-2 * time.Hour)} {
		if err := traficweb.EnregistrerHeure(ctx, b.c.db, idVps, &protocole.TraficWebHeure{Heure: h.Unix(), Sites: []protocole.TraficWebHeureSite{{
			Site: "cloud.exemple.fr", Serveur: "traefik", Requetes: 100,
			Chemins:   []protocole.DirectCompte{{Nom: "/index.php", N: 90}, {Nom: "/wp-login.php", N: 10, E4xx: 10}},
			Clients:   []protocole.DirectCompte{{Nom: "198.51.100.7", N: 90}, {Nom: "203.0.113.66", N: 10, E4xx: 10}},
			Logiciels: []protocole.DirectCompte{{Nom: "Firefox", N: 90}, {Nom: "robot zgrab", N: 10, E4xx: 10}},
			Codes:     []protocole.DirectCompte{{Nom: "200", N: 90}, {Nom: "404", N: 10, E4xx: 10}},
		}}}, nil, fuseau.Load()); err != nil {
			t.Fatal(err)
		}
	}
	_, corps, _ := b.get(cl, "/web-traffic?periode=1h")
	for _, a := range []string{`id="classements"`, "dernière heure complète", "/wp-login.php", "198.51.100.7", string(avecFiches("203.0.113.66")) + " ⚠", "robot zgrab",
		"Pays : activer la GeoIP", "Masquer aussi l&#39;historique"} {
		if a == "Masquer aussi l&#39;historique" {
			// Réglage « entières » : bouton absent (Réglages › Trafic web).
			_, reg, _ := b.get(cl, "/settings/web-traffic")
			if strings.Contains(reg, a) || strings.Contains(reg, "mask-history") || !strings.Contains(reg, "Adresses des clients") {
				t.Error("bouton Masquer montré avec des adresses entières")
			}
			continue
		}
		if !strings.Contains(corps, a) {
			t.Errorf("page : %q absent", a)
		}
	}
	// Sans pays reçu (GeoIP coupée) : pas de carte du monde.
	if strings.Contains(corps, `id="carte"`) {
		t.Error("carte du monde montrée sans aucun pays")
	}
	// 24 h : les deux heures additionnées.
	if _, corps, _ = b.get(cl, "/web-traffic?periode=24h"); !strings.Contains(corps, "/index.php</span><a class=\"twd-n\" href=\"/web-traffic/requests?chemin=%2Findex.php\" title=\"ses requêtes en direct\">180") {
		t.Error("24 h : chemins non additionnés")
	}
	// 7 j : cumuls par jour, mêmes nombres.
	if _, corps, _ = b.get(cl, "/web-traffic?periode=7j"); !strings.Contains(corps, "/index.php</span><a class=\"twd-n\" href=\"/web-traffic/requests?chemin=%2Findex.php\" title=\"ses requêtes en direct\">180") ||
		!strings.Contains(corps, "7 derniers jours") {
		t.Error("7 j : cumuls par jour")
	}
	// Filtre sur une autre machine : rien.
	if _, corps, _ = b.get(cl, "/web-traffic?periode=1h&machine=web1"); !strings.Contains(corps, "Aucun classement reçu") {
		t.Error("filtre machine : classements d'une autre machine")
	}

	// Adresses masquées : bouton montré ; sans confirmation, refusé.
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "detail": {"1"}, "adresses": {traficweb.AdressesMasquees}}
	if code, _, _ := b.post(cl, "/web-traffic/detail", v); code != http.StatusSeeOther {
		t.Fatalf("réglage : %d", code)
	}
	if _, corps, _ = b.get(cl, "/settings/web-traffic"); !strings.Contains(corps, "mask-history") {
		t.Fatal("bouton Masquer absent")
	}
	v = url.Values{"csrf": {b.csrf(cl, "/settings/web-traffic")}, "retour": {"/settings/web-traffic"}}
	// Refus : retour sans l'ancre (message en haut de la page).
	if _, _, h := b.post(cl, "/web-traffic/mask-history", v); h.Get("Location") != "/settings/web-traffic" {
		t.Errorf("retour : %s", h.Get("Location"))
	}
	if _, corps, _ = b.get(cl, "/web-traffic?periode=1h"); !strings.Contains(corps, "198.51.100.7") {
		t.Error("masqué sans confirmation")
	}
	v.Set("confirmer", "1")
	v.Set("csrf", b.csrf(cl, "/web-traffic"))
	if _, _, h := b.post(cl, "/web-traffic/mask-history", v); h.Get("Location") != "/settings/web-traffic#detail" {
		t.Errorf("retour : %s", h.Get("Location"))
	}
	if _, corps, _ = b.get(cl, "/web-traffic?periode=1h"); strings.Contains(corps, "198.51.100.7") || !strings.Contains(corps, "198.51.100.x") {
		t.Error("historique non masqué")
	}
	var n int
	_ = b.c.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'masquer_historique_trafic_web'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit : %d", n)
	}

	// Détail coupé : plus de carte.
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "adresses": {traficweb.AdressesMasquees}}
	b.post(cl, "/web-traffic/detail", v)
	if _, corps, _ = b.get(cl, "/web-traffic?periode=1h"); strings.Contains(corps, `id="classements"`) {
		t.Error("détail coupé : classements montrés")
	}

	// Effacer : classements effacés aussi.
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "confirmer": {"1"}}
	b.post(cl, "/web-traffic/erase", v)
	_ = b.c.db.QueryRow(`SELECT (SELECT COUNT(*) FROM trafic_web_heure) + (SELECT COUNT(*) FROM trafic_web_heure_site)`).Scan(&n)
	if n != 0 {
		t.Errorf("effacer : %d lignes de classements restent", n)
	}
}

// Carte du monde des requêtes par pays (SPEC § 242) : pays rangés à la
// réception (GeoIP), couleur selon le nombre, infobulle, rien de privé.
func TestTraficWebCarteMonde(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps", "web1")
	b.metriquesSimulees(t, seriesTraficWebTest())
	ctx := context.Background()
	idVps, _ := flotte.IDMachine(ctx, b.c.db, "vps")
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}}
	if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("modules : %d", code)
	}
	pays := func(a netip.Addr) string {
		switch {
		case strings.HasPrefix(a.String(), "198.51.100."):
			return "FR"
		case strings.HasPrefix(a.String(), "203.0.113."):
			return "US"
		}
		return ""
	}
	h := b.h.maintenant().Truncate(time.Hour).Add(-time.Hour)
	if err := traficweb.EnregistrerHeure(ctx, b.c.db, idVps, &protocole.TraficWebHeure{Heure: h.Unix(), Sites: []protocole.TraficWebHeureSite{{
		Site: "cloud.exemple.fr", Serveur: "nginx", Requetes: 1010,
		Clients: []protocole.DirectCompte{{Nom: "198.51.100.7", N: 1000}, {Nom: "203.0.113.66", N: 9}, {Nom: "192.168.1.10", N: 1}},
	}}}, pays, fuseau.Load()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(cl, "/web-traffic?periode=1h")
	for _, a := range []string{`id="carte"`, "D'où viennent les requêtes", "pays : 2", `class="tw-monde ca-monde"`,
		// Pays colorés, cliquables : requêtes de ce pays (onglet Requêtes HTTP).
		`<a href="/web-traffic/requests?pays=FR"><path id="cp-FR" d=`, `class="pays n5 ct5"><title>France : 1`, "000 requêtes · clic : ses requêtes en direct</title>",
		`<a href="/web-traffic/requests?pays=US">`, `class="pays n0 ct0"><title>Allemagne : aucune</title>`,
		// Ronds chiffrés, traits vers vos serveurs (France par défaut : pas
		// de trait depuis la France), point « vos serveurs ».
		`data-rond="US"`, `class="trait"`, `<title>Vos serveurs</title>`} {
		if !strings.Contains(corps, a) {
			t.Errorf("carte : %q absent", a)
		}
	}
	if !strings.Contains(corps, "États-Unis : 9 requêtes") || strings.Count(corps, `class="trait"`) != 1 {
		t.Errorf("carte : États-Unis absents ou %d traits (1 attendu)", strings.Count(corps, `class="trait"`))
	}
	// Filtre Machine : gardé dans le lien vers les requêtes.
	if _, corps, _ = b.get(cl, "/web-traffic?periode=1h&machine=vps"); !strings.Contains(corps, `href="/web-traffic/requests?machine=vps&amp;pays=FR"`) {
		t.Error("carte : filtre machine absent du lien")
	}
	// Codes invalides et nombres nuls écartés ; rien sans pays.
	k := carteHeuresTW(i18n.FR, []traficweb.Classement{{Nom: "FR", N: 3}, {Nom: "??", N: 5}, {Nom: "DE", N: 0}}, centresPays["FR"], func(code string) string { return "?pays=" + code })
	if k == nil || k.NbPays != 1 || len(k.Ronds.Europe) != 1 || len(k.Ronds.Monde) != 0 || len(k.Traits) != 0 {
		t.Errorf("carteHeuresTW : %+v", k)
	}
	if carteHeuresTW(i18n.FR, nil, centresPays["FR"], func(code string) string { return "?pays=" + code }) != nil {
		t.Error("carteHeuresTW sans pays : nil attendu")
	}
	// Anglais : noms des pays traduits.
	if k := carteHeuresTW(i18n.EN, []traficweb.Classement{{Nom: "DE", N: 3}}, centresPays["FR"], func(code string) string { return "?pays=" + code }); k == nil || !strings.Contains(fmt.Sprint(k.Pays), "Germany") {
		t.Error("carteHeuresTW : noms anglais absents")
	}
}
