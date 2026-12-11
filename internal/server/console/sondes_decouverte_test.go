// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Services trouvés sur le LAN (SPEC § 197) : propositions sur la page
// Sondes (noms de l'IPAM, déjà couverts retirés, adresse publique
// ignorée), ajout recalculé côté serveur (une clé inventée est ignorée).
func TestDecouverteSondes(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES
		('coll', 'approuvee', 'collecteur', 'maison', 1, 1), ('nas', 'approuvee', 'agent', 'maison', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][3]string{{"192.168.1.5", "", "nas"}, {"192.168.1.20", "imprimante-salon", ""}} {
		a := netip.MustParseAddr(x[0]).As16()
		if _, err := b.c.db.Exec(`INSERT INTO ipam_adresses(octets, adresse, nom, machine, premiere, derniere) VALUES (?, ?, ?, ?, 1, 1)`,
			a[:], x[0], x[1], x[2]); err != nil {
			t.Fatal(err)
		}
	}
	// Une sonde existe déjà pour le SSH du NAS.
	if err := flotte.EnregistrerSondes(ctx, b.c.db, []essais.Sonde{{Nom: "nas ssh", Type: essais.TCP, Cible: "192.168.1.5:22", Depuis: "coll"}}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	p := func(adresse, port string) serieTest {
		return serieTest{[]string{"__name__", "mirador_decouverte_port", "instance", "coll", "job", "decouverte", "adresse", adresse, "port", port}, constante(1)}
	}
	b.metriquesSimulees(t, []serieTest{p("192.168.1.5", "22"), p("192.168.1.5", "5001"), p("192.168.1.20", "631"),
		p("192.168.1.30", "8006"), p("203.0.113.9", "80")})
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/probes")
	for _, attendu := range []string{`id="decouverte"`, "Services trouvés sur le LAN", "nas DSM 5001", "https://192.168.1.5:5001/",
		"imprimante-salon CUPS 631", "192.168.1.30 Proxmox 8006", "https://192.168.1.30:8006/", "1 déjà surveillé(s)",
		`value="coll|192.168.1.5|5001"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Sondes : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "203.0.113.9") || strings.Contains(corps, "nas SSH 22") {
		t.Error("adresse publique ou service déjà surveillé proposé")
	}
	_, _, h := b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "code": {b.code(secret)}, "action": {"decouverte"},
		"d": {"coll|192.168.1.5|5001", "coll|192.168.1.30|8006", "autre|10.0.0.1|22"}})
	if loc := h.Get("Location"); loc != "/probes" {
		t.Errorf("retour : %q", loc)
	}
	l, _ := flotte.LireSondes(ctx, b.c.db)
	if len(l) != 3 {
		t.Fatalf("sondes : %+v", l)
	}
	par := map[string]essais.Sonde{}
	for _, s := range l {
		par[s.Nom] = s
	}
	for _, n := range []string{"nas DSM 5001", "192.168.1.30 Proxmox 8006"} {
		if s := par[n]; s.Depuis != "coll" || s.Type != essais.HTTP || !s.NonVerifie {
			t.Errorf("sonde ajoutée %q : %+v", n, s)
		}
	}
	if par["nas DSM 5001"].Machine != "nas" || par["192.168.1.30 Proxmox 8006"].Machine != "" {
		t.Error("machine liée : nas pour son adresse, aucune pour l'appareil inconnu")
	}
	// Déjà ajoutés : plus proposés, ni ajoutés une 2e fois.
	b.h.avancer(31 * time.Second) // code à usage unique
	_, corps, _ = b.get(cl, "/probes")
	if strings.Contains(corps, `value="coll|192.168.1.5|5001"`) {
		t.Error("service ajouté encore proposé")
	}
	_, _, h = b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "code": {b.code(secret)}, "action": {"decouverte"},
		"d": {"coll|192.168.1.5|5001"}})
	_, corps, _ = b.get(cl, h.Get("Location"))
	if l2, _ := flotte.LireSondes(ctx, b.c.db); len(l2) != 3 || !strings.Contains(corps, "Services cochés introuvables") {
		t.Errorf("ajout en double : %d sondes", len(l2))
	}
}

// Réglage coupé et rien de trouvé : un lien vers Réglages › IPAM.
func TestDecouverteCoupee(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/probes")
	if !strings.Contains(corps, "chercher les services du LAN") || strings.Contains(corps, `id="decouverte"`) {
		t.Error("lien vers le réglage attendu, sans bloc")
	}
}
