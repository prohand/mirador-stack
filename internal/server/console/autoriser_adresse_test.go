// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/web"
)

// Retour du 26/11 (dns2 refusé une minute en IPv4) : « Autoriser cette
// adresse » ajoute l'adresse refusée à la liste, avec le code 2FA ; une
// autre adresse est refusée.
func TestAutoriserAdresseRefusee(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	b.machinesApprouvees(t, "dns2")
	mem := &stockage.Memoire{}
	ing := ingestion.Nouvelle(ingestion.Options{DB: b.db, Metriques: mem, Logs: stockage.LogsMemoire{Memoire: mem}, Maintenant: b.h.maintenant})
	b.c.opt.Ingestion = ing
	token, err := flotte.TokenManuel(ctx, b.db, "dns2", "admin", b.h.maintenant())
	if err != nil {
		t.Fatal(err)
	}
	if err := flotte.DefinirIPs(ctx, b.db, "dns2", "2001:db8::618", "admin", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	// Envoi depuis une adresse IPv4 non autorisée : refusé (403).
	h := web.IPClient(nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, liberer, ok := ing.Accueillir(w, r); ok {
			liberer()
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	r := httptest.NewRequest(http.MethodPost, "/api/agent/v1/heartbeat", nil)
	r.RemoteAddr = "203.0.113.7:40000"
	w := httptest.NewRecorder()
	r.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("envoi : %d, 403 attendu", w.Code)
	}

	cl, secret := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/machines/dns2")
	if !strings.Contains(corps, `value="ips_ajouter"`) || !strings.Contains(corps, `name="adresse" value="203.0.113.7"`) {
		t.Fatal("bouton « Autoriser cette adresse » absent")
	}
	csrf := b.csrf(cl, "/machines/dns2")
	// Une autre adresse que celle du refus : refusée.
	b.post(cl, "/machines/dns2", url.Values{"csrf": {csrf}, "action": {"ips_ajouter"}, "adresse": {"198.51.100.9"}, "code": {b.code(secret)}})
	if m := machineNommee(t, b, "dns2"); m.IPsAutorisees != "2001:db8::618/128" {
		t.Fatalf("adresse quelconque ajoutée : %q", m.IPsAutorisees)
	}
	b.h.avancer(31 * time.Second) // code 2FA suivant (anti-rejeu)
	b.post(cl, "/machines/dns2", url.Values{"csrf": {csrf}, "action": {"ips_ajouter"}, "adresse": {"203.0.113.7"}, "code": {b.code(secret)}})
	if m := machineNommee(t, b, "dns2"); !adresseAutorisee("203.0.113.7", m.IPsAutorisees) || !adresseAutorisee("2001:db8::618", m.IPsAutorisees) {
		t.Fatalf("adresses après l'ajout : %q", m.IPsAutorisees)
	}
	if _, corps, _ = b.get(cl, "/machines/dns2"); strings.Contains(corps, `value="ips_ajouter"`) {
		t.Error("bouton encore proposé pour une adresse autorisée")
	}
}

func machineNommee(t *testing.T, b *banc, nom string) flotte.InfoMachine {
	t.Helper()
	ms, err := flotte.ListerMachines(t.Context(), b.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Nom == nom {
			return m
		}
	}
	t.Fatalf("machine %s introuvable", nom)
	return flotte.InfoMachine{}
}

func TestAdresseAutorisee(t *testing.T) {
	for _, c := range []struct {
		adresse, liste string
		ok             bool
	}{
		{"203.0.113.7", "", true},
		{"203.0.113.7", "203.0.113.0/24", true},
		{"203.0.113.7", "2001:db8::/32", false},
		{"2001:db8::618", "185.0.0.1, 2001:db8::/32", true},
		{"pas une adresse", "203.0.113.0/24", false},
	} {
		if g := adresseAutorisee(c.adresse, c.liste); g != c.ok {
			t.Errorf("%q dans %q : %v", c.adresse, c.liste, g)
		}
	}
}

// SPEC § 155 : un refus depuis une adresse privée (ex. 172.18.2.2, réseau
// Docker du VPS) ne propose pas « Autoriser cette adresse » ; la page dit de
// vérifier MIRADOR_PROXY, et l'ajout forcé par le formulaire est refusé.
func TestRefusAdressePrivee(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	b.machinesApprouvees(t, "vps1")
	mem := &stockage.Memoire{}
	ing := ingestion.Nouvelle(ingestion.Options{DB: b.db, Metriques: mem, Logs: stockage.LogsMemoire{Memoire: mem}, Maintenant: b.h.maintenant})
	b.c.opt.Ingestion = ing
	token, err := flotte.TokenManuel(ctx, b.db, "vps1", "admin", b.h.maintenant())
	if err != nil {
		t.Fatal(err)
	}
	if err := flotte.DefinirIPs(ctx, b.db, "vps1", "2001:db8::618", "admin", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	h := web.IPClient(nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, liberer, ok := ing.Accueillir(w, r); ok {
			liberer()
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	r := httptest.NewRequest(http.MethodPost, "/api/agent/v1/heartbeat", nil)
	r.RemoteAddr = "172.18.2.2:40000" // conteneur Docker, pas la machine
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("envoi : %d, 403 attendu", w.Code)
	}

	cl, secret := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/machines/vps1")
	if strings.Contains(corps, `value="ips_ajouter"`) {
		t.Error("bouton « Autoriser cette adresse » proposé pour une adresse privée")
	}
	if !strings.Contains(corps, "MIRADOR_PROXY") || !strings.Contains(corps, "172.18.2.2") {
		t.Error("le message ne dit pas de vérifier MIRADOR_PROXY")
	}
	csrf := b.csrf(cl, "/machines/vps1")
	b.post(cl, "/machines/vps1", url.Values{"csrf": {csrf}, "action": {"ips_ajouter"}, "adresse": {"172.18.2.2"}, "code": {b.code(secret)}})
	if m := machineNommee(t, b, "vps1"); m.IPsAutorisees != "2001:db8::618/128" {
		t.Fatalf("adresse privée ajoutée : %q", m.IPsAutorisees)
	}
}

func TestIPPrivee(t *testing.T) {
	cas := map[string]bool{
		"172.18.2.2":                  true,
		"10.0.0.1":                    true,
		"192.168.1.10":                true,
		"127.0.0.1":                   true,
		"fd00::1":                     true,
		"fe80::1":                     true,
		"::ffff:10.0.0.1":             true,
		"203.0.113.7":                 false,
		"45.147.98.154":               false,
		"2a09:6383:0:2:45:147:98:154": false,
	}
	for s, attendu := range cas {
		if obtenu := ipPrivee(netip.MustParseAddr(s)); obtenu != attendu {
			t.Errorf("ipPrivee(%s) = %v, attendu %v", s, obtenu, attendu)
		}
	}
}
