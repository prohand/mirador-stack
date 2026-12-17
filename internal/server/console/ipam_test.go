// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/ipam"
)

// ipamOctets : adresse sur 16 octets, comme dans la base (ipam.octets).
func ipamOctets(s string) []byte {
	b := netip.MustParseAddr(s).Unmap().As16()
	return b[:]
}

// ipamDonnees : un sous-réseau 192.168.10.0/24 avec une machine du parc, un
// appareil UniFi, un inconnu, un conflit (deux MAC à 10 min d'écart), et une
// adresse de VPS hors sous-réseau.
func (b *banc) ipamDonnees(t *testing.T) {
	t.Helper()
	ts := b.h.maintenant().Unix()
	p := netip.MustParsePrefix("192.168.10.0/24")
	if _, err := b.db.Exec(`INSERT INTO ipam_reseaux(prefixe, debut, fin, nom, site, premiere, derniere) VALUES (?, ?, ?, 'eth0 de pve1', '', ?, ?)`,
		p.String(), ipamOctets("192.168.10.0"), ipamOctets("192.168.10.255"), ts-86400, ts); err != nil {
		t.Fatal(err)
	}
	for _, a := range []struct {
		ip, mac, nom, machine, iface string
		sources                      int
		age                          int64
	}{
		{"192.168.10.1", "aa:bb:cc:00:00:01", "", "pve1", "eth0", 1, 0},
		{"192.168.10.20", "aa:bb:cc:00:00:20", "borne-salon", "", "", 2, 0},
		{"192.168.10.50", "aa:bb:cc:00:00:50", "", "", "", 1, 0},
		{"192.168.10.60", "aa:bb:cc:00:00:61", "", "", "", 1, 0},
		{"192.168.10.60", "aa:bb:cc:00:00:62", "", "", "", 1, 600},
		{"203.0.113.5", "aa:bb:cc:00:00:99", "", "vps1", "ens3", 1, 0},
	} {
		if _, err := b.db.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, nom, machine, interface, site, sources, premiere, derniere) VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
			ipamOctets(a.ip), a.mac, a.ip, a.nom, a.machine, a.iface, a.sources, ts-86400, ts-a.age); err != nil {
			t.Fatal(err)
		}
	}
}

// connecterLecture : compte en lecture seule « lea », connecté avec sa 2FA.
func (b *banc) connecterLecture(t *testing.T) *http.Client {
	t.Helper()
	if err := auth.CreerUtilisateur(context.Background(), b.db, "lea", auth.RoleLecture, "mot de passe de lea", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	lea := b.client()
	b.post(lea, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, c2fa, _ := b.get(lea, "/login/2fa-setup")
	sl := strings.ReplaceAll(trouver(t, reSecret, c2fa), " ", "")
	b.post(lea, "/login/2fa-setup", url.Values{"csrf": {trouver(t, reCSRF, c2fa)}, "code": {b.code(sl)}})
	return lea
}

func (b *banc) nbAudit(action string) int {
	var n int
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = ?`, action).Scan(&n)
	return n
}

// Adresses IP (demande du 08/12, SPEC § 158) : désactivé par défaut (404, pas
// de menu) ; activé : pages lisibles par tous les comptes, notes et réglages
// réservés aux administrateurs et audités.
func TestIpamInterface(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.ipamDonnees(t)

	// 1. Désactivé : 404, pas d'entrée de menu ; la page de réglages existe.
	code, corps, _ := b.get(cl, "/ipam")
	if code != http.StatusNotFound || !strings.Contains(corps, "IPAM est désactivé") {
		t.Fatalf("désactivé : %d", code)
	}
	if strings.Contains(corps, `href="/ipam"`) {
		t.Error("entrée de menu présente alors que l'IPAM est désactivé")
	}
	if code, _, _ := b.get(cl, "/ipam/subnet?p=192.168.10.0/24"); code != http.StatusNotFound {
		t.Errorf("sous-réseau, désactivé : %d", code)
	}
	code, corps, _ = b.get(cl, "/settings/ipam")
	if code != http.StatusOK || !strings.Contains(corps, "Activer les adresses IP") {
		t.Fatalf("réglages : %d", code)
	}

	// 2. Activation : enregistrée, auditée.
	csrf := b.csrf(cl, "/settings/ipam")
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "actif": {"1"}, "agents": {"1"}, "unifi": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	if b.nbAudit("reglages_ipam") != 1 {
		t.Error("activation non auditée")
	}
	// Valeur fausse : refusée, rien de changé.
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "actif": {"1"}, "agents": {"1"},
		"libre_jours": {"0"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	if b.nbAudit("reglages_ipam") != 1 {
		t.Error("réglage faux accepté")
	}
	// Priorité des noms (SPEC § 164) : « dhcp » rangé, valeur inconnue
	// refusée ; formulaire sans le champ : valeur gardée.
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "actif": {"1"}, "agents": {"1"}, "unifi": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}, "noms_priorite": {"dhcp"}})
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "actif": {"1"}, "agents": {"1"}, "unifi": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}, "noms_priorite": {"autre"}})
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "actif": {"1"}, "agents": {"1"}, "unifi": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	if r, _ := ipam.Lire(context.Background(), b.db); r.NomsPriorite != ipam.PrioriteDHCP {
		t.Errorf("priorité des noms : %q", r.NomsPriorite)
	}
	if _, c, _ := b.get(cl, "/settings/ipam"); !strings.Contains(c, `<option value="dhcp" selected>`) {
		t.Error("priorité des noms non relue dans le formulaire")
	}

	// 3. Page principale.
	code, corps, _ = b.get(cl, "/ipam")
	if code != http.StatusOK {
		t.Fatalf("activé : %d", code)
	}
	for _, attendu := range []string{"<h1>IPAM</h1>", `href="/ipam"`, "192.168.10.0/24", "eth0 de pve1",
		"1 conflit", "1 adresse publique", `href="/ipam/subnet?p=toutes&amp;type=publiques"`,
		`href="/ipam/subnet?p=publiques"` /* nombre hors sous-réseau = même liste (SPEC § 230.3) */} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	// Cartes cliquables (amélioration du 08/12) : inconnus et conflits mènent
	// à la liste de toutes les adresses, filtrée.
	for _, attendu := range []string{`href="/ipam/subnet?p=toutes"`, `href="/ipam/subnet?p=toutes&amp;f=inconnues"`,
		`href="/ipam/subnet?p=toutes&amp;f=conflits"`, "Plage DHCP", "Sources"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	// Toutes les adresses : tous sous-réseaux confondus, avec la colonne Réseau.
	code, corps, _ = b.get(cl, "/ipam/subnet?p=toutes")
	if code != http.StatusOK {
		t.Fatalf("toutes : %d", code)
	}
	for _, attendu := range []string{"192.168.10.20", "203.0.113.5", `href="/ipam/subnet?p=192.168.10.0%2F24#`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("toutes : %q absent", attendu)
		}
	}
	// Filtre par source : UniFi garde la borne, écarte pve1.
	if _, c, _ := b.get(cl, "/ipam/subnet?p=toutes&src=unifi"); !strings.Contains(c, "borne-salon") || strings.Contains(c, ">192.168.10.1<") {
		t.Error("toutes, source UniFi : filtre faux")
	}
	// Inconnus : 192.168.10.50 oui, la borne nommée non.
	if _, c, _ := b.get(cl, "/ipam/subnet?p=toutes&f=inconnues"); !strings.Contains(c, "192.168.10.50") || strings.Contains(c, "borne-salon") {
		t.Error("toutes, inconnus : filtre faux")
	}
	// IP publiques (retour du 08/12) : carte en haut de la page, filtre
	// « Type » et étiquette dans la colonne Réseau.
	if _, c, _ := b.get(cl, "/ipam"); !strings.Contains(c, `href="/ipam/subnet?p=toutes&amp;type=publiques"`) {
		t.Error("carte Adresses publiques absente")
	}
	if _, c, _ := b.get(cl, "/ipam/subnet?p=toutes&type=publiques"); !strings.Contains(c, "203.0.113.5") || !strings.Contains(c, "IP publique") || strings.Contains(c, "192.168.10.50") {
		t.Error("toutes, publiques : filtre faux")
	}
	if _, c, _ := b.get(cl, "/ipam/subnet?p=toutes&type=privees"); strings.Contains(c, "203.0.113.5") || !strings.Contains(c, "192.168.10.50") {
		t.Error("toutes, privées : filtre faux")
	}
	// VLAN inconnu : aucune adresse.
	if _, c, _ := b.get(cl, "/ipam/subnet?p=toutes&vlan=42"); strings.Contains(c, "192.168.10.50") {
		t.Error("toutes, VLAN 42 : adresse non filtrée")
	}
	// Recherche par MAC.
	if _, c, _ := b.get(cl, "/ipam?q=aa:bb:cc:00:00:20"); !strings.Contains(c, "borne-salon") {
		t.Error("recherche par MAC : borne-salon absente")
	}

	// 4. Sous-réseau : plan, liste, filtre.
	code, corps, _ = b.get(cl, "/ipam/subnet?p=192.168.10.0/24")
	if code != http.StatusOK {
		t.Fatalf("sous-réseau : %d", code)
	}
	for _, attendu := range []string{`class="ipam-grille"`, `class="m" title="192.168.10.1 : pve1"`, `class="c" title="192.168.10.20 : borne-salon"`,
		`class="v" title="192.168.10.50 : inconnu"`, `class="x" title="192.168.10.60 : conflit"`, `class="r" title="192.168.10.0 : réseau / diffusion"`,
		`id="a-192-168-10-1"`, `name="note"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("sous-réseau : %q absent", attendu)
		}
	}
	if _, c, _ := b.get(cl, "/ipam/subnet?p=192.168.10.0/24&f=conflits"); !strings.Contains(c, "192.168.10.60") || strings.Contains(c, "<code class=\"sans-coupure\">192.168.10.1</code>") {
		t.Error("filtre conflits")
	}
	if _, c, _ := b.get(cl, "/ipam/subnet?p=192.168.10.0/24&f=libres"); !strings.Contains(c, "192.168.10.2") {
		t.Error("filtre libres : 192.168.10.2 absente")
	}
	// Adresse publique d'un VPS : bloc « Adresses publiques » (retour du
	// 08/12), pas « hors sous-réseau ».
	if _, c, _ := b.get(cl, "/ipam/subnet?p=publiques"); !strings.Contains(c, "203.0.113.5") || !strings.Contains(c, "vps1") {
		t.Error("adresses publiques : 203.0.113.5 absente")
	}
	if _, c, _ := b.get(cl, "/ipam/subnet?p=autres"); strings.Contains(c, "203.0.113.5") {
		t.Error("adresse publique listée hors sous-réseau")
	}
	if code, _, _ := b.get(cl, "/ipam/subnet?p=10.99.0.0/16"); code == http.StatusOK {
		t.Error("sous-réseau inconnu servi")
	}

	// 5. Notes : enregistrées et auditées ; retour hors /ipam ignoré.
	csrf = b.csrf(cl, "/ipam/subnet?p=192.168.10.0/24")
	_, _, h := b.post(cl, "/ipam/note", url.Values{"csrf": {csrf}, "genre": {"a"}, "valeur": {"192.168.10.50"}, "note": {"imprimante du bureau"},
		"retour": {"https://exemple.org/"}})
	if loc := h.Get("Location"); strings.Contains(loc, "exemple.org") {
		t.Errorf("retour vers un autre site : %q", loc)
	}
	b.post(cl, "/ipam/note", url.Values{"csrf": {csrf}, "genre": {"r"}, "valeur": {"192.168.10.0/24"}, "note": {"LAN maison"},
		"retour": {"/ipam/subnet?p=192.168.10.0/24"}})
	if b.nbAudit("ipam_note") != 2 {
		t.Errorf("notes auditées : %d, attendu 2", b.nbAudit("ipam_note"))
	}
	_, corps, _ = b.get(cl, "/ipam/subnet?p=192.168.10.0/24")
	if !strings.Contains(corps, `value="imprimante du bureau"`) || !strings.Contains(corps, "LAN maison") {
		t.Error("notes absentes de la page")
	}
	if _, c, _ := b.get(cl, "/ipam?q=imprimante"); !strings.Contains(c, "192.168.10.50") {
		t.Error("recherche dans les notes")
	}
	// Nom saisi à la main (SPEC § 164) : rangé, audité, relu ; trop long
	// refusé.
	b.post(cl, "/ipam/note", url.Values{"csrf": {csrf}, "genre": {"n"}, "valeur": {"192.168.10.50"}, "note": {"Imprimante HP"},
		"retour": {"/ipam/subnet?p=192.168.10.0/24"}})
	b.post(cl, "/ipam/note", url.Values{"csrf": {csrf}, "genre": {"n"}, "valeur": {"192.168.10.51"}, "note": {strings.Repeat("x", 65)},
		"retour": {"/ipam/subnet?p=192.168.10.0/24"}})
	if b.nbAudit("ipam_nom") != 1 || ipam.LireNote(context.Background(), b.db, "n:192.168.10.50") != "Imprimante HP" {
		t.Errorf("nom saisi : %d audit(s)", b.nbAudit("ipam_nom"))
	}
	if _, c, _ := b.get(cl, "/ipam/subnet?p=192.168.10.0/24"); !strings.Contains(c, `value="Imprimante HP"`) || !strings.Contains(c, `name="genre" value="n"`) {
		t.Error("nom saisi absent de la page")
	}

	// 6. Compte en lecture : voit tout, ne règle rien.
	lea := b.connecterLecture(t)
	code, corps, _ = b.get(lea, "/ipam/subnet?p=192.168.10.0/24")
	if code != http.StatusOK || !strings.Contains(corps, "imprimante du bureau") {
		t.Fatalf("lecture : %d", code)
	}
	if strings.Contains(corps, `action="/ipam/note"`) {
		t.Error("lecture : formulaire de note visible")
	}
	if _, c, _ := b.get(lea, "/"); !strings.Contains(c, `href="/ipam"`) {
		t.Error("lecture : entrée de menu absente")
	}
	_, cl2, _ := b.get(lea, "/ipam")
	b.post(lea, "/ipam/note", url.Values{"csrf": {trouver(t, reCSRF, cl2)}, "genre": {"a"}, "valeur": {"192.168.10.50"}, "note": {"pirate"}})
	if b.nbAudit("ipam_note") != 2 {
		t.Error("lecture : note acceptée")
	}

	// 7. Désactivation : de nouveau 404, notes gardées.
	b.post(cl, "/settings/ipam", url.Values{"csrf": {b.csrf(cl, "/settings/ipam")},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	if code, _, _ := b.get(cl, "/ipam"); code != http.StatusNotFound {
		t.Errorf("désactivé à nouveau : %d", code)
	}
	if _, c, _ := b.get(cl, "/"); strings.Contains(c, `href="/ipam"`) {
		t.Error("menu après désactivation")
	}
	var n int
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM ipam_notes`).Scan(&n)
	if n != 3 { // deux notes et un nom saisi
		t.Errorf("notes après désactivation : %d", n)
	}
}

// Sous-réseaux regroupés par site : sites nommés dans l'ordre, « sans site »
// à la fin ; un seul site : un seul groupe sans titre.
func TestGroupesReseaux(t *testing.T) {
	ls := []ligneReseauIpam{{Prefixe: "10.0.0.0/24"}, {Prefixe: "10.1.0.0/24", Site: "paris"}, {Prefixe: "10.2.0.0/24", Site: "lyon"}, {Prefixe: "10.3.0.0/24", Site: "paris"}}
	g := groupesReseaux(ls)
	if len(g) != 3 || g[0].Site != "lyon" || g[1].Site != "paris" || g[2].Site != "" || len(g[1].Lignes) != 2 {
		t.Errorf("groupes : %+v", g)
	}
	if g := groupesReseaux(ls[1:2]); len(g) != 1 || g[0].Site != "" {
		t.Errorf("un seul site : %+v", g)
	}
}

// Sous-réseau créé à la main (SPEC § 165) : formulaire, création auditée,
// page du sous-réseau, refus en double, suppression ; un sous-réseau
// trouvé ne se supprime pas ; un compte en lecture ne crée rien.
func TestIpamReseauManuel(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.ipamDonnees(t)
	csrf := b.csrf(cl, "/settings/ipam")
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "actif": {"1"}, "agents": {"1"}, "unifi": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	_, corps, _ := b.get(cl, "/ipam")
	if !strings.Contains(corps, `action="/ipam/reseau"`) {
		t.Fatal("formulaire d'ajout absent")
	}
	csrf = trouver(t, reCSRF, corps)
	creer := url.Values{"csrf": {csrf}, "action": {"creer"}, "prefixe": {"192.168.40.0/24"}, "nom": {"VLAN caméras"}, "vlan": {"40"}}
	_, _, h := b.post(cl, "/ipam/reseau", creer)
	if loc := h.Get("Location"); !strings.Contains(loc, "/ipam/subnet?p=192.168.40.0%2F24") {
		t.Errorf("retour après création : %q", loc)
	}
	if b.nbAudit("ipam_reseau_cree") != 1 {
		t.Error("création non auditée")
	}
	code, corps, _ := b.get(cl, "/ipam/subnet?p=192.168.40.0/24")
	if code != 200 || !strings.Contains(corps, "VLAN caméras") || !strings.Contains(corps, "VLAN 40") || !strings.Contains(corps, `value="supprimer"`) {
		t.Fatalf("page du sous-réseau créé : %d", code)
	}
	if _, c, _ := b.get(cl, "/ipam"); !strings.Contains(c, "192.168.40.0/24") || !strings.Contains(c, "créé à la main") {
		t.Error("sous-réseau créé absent de la liste")
	}
	// En double, ou réseau mal écrit : refusés.
	b.post(cl, "/ipam/reseau", creer)
	creer.Set("prefixe", "192.168.41.1/24")
	b.post(cl, "/ipam/reseau", creer)
	if b.nbAudit("ipam_reseau_cree") != 1 {
		t.Error("double ou réseau faux accepté")
	}
	// Refus avec les noms du formulaire : saisie réaffichée, formulaire
	// ouvert (SPEC § 230.3).
	b.post(cl, "/ipam/reseau", url.Values{"csrf": {csrf}, "action": {"creer"}, "reseau_prefixe": {"192.168.42.1/24"},
		"reseau_nom": {"VLAN imprimantes"}, "reseau_vlan": {"42"}})
	if _, c, _ := b.get(cl, "/ipam"); !strings.Contains(c, `id="ajout-reseau" open`) || !strings.Contains(c, `value="VLAN imprimantes"`) ||
		!strings.Contains(c, `value="192.168.42.1/24"`) {
		t.Error("saisie du sous-réseau refusé perdue")
	}
	if _, c, _ := b.get(cl, "/ipam"); strings.Contains(c, `value="VLAN imprimantes"`) {
		t.Error("saisie réaffichée deux fois")
	}
	// Sous-réseau trouvé : pas de bouton, suppression refusée.
	if _, c, _ := b.get(cl, "/ipam/subnet?p=192.168.10.0/24"); strings.Contains(c, `value="supprimer"`) {
		t.Error("bouton Supprimer sur un sous-réseau trouvé")
	}
	b.post(cl, "/ipam/reseau", url.Values{"csrf": {csrf}, "action": {"supprimer"}, "prefixe": {"192.168.10.0/24"}})
	if b.nbAudit("ipam_reseau_supprime") != 0 {
		t.Error("sous-réseau trouvé supprimé")
	}
	// Compte en lecture : refusé.
	lea := b.connecterLecture(t)
	_, cl2, _ := b.get(lea, "/ipam")
	if strings.Contains(cl2, `action="/ipam/reseau"`) {
		t.Error("lecture : formulaire d'ajout visible")
	}
	b.post(lea, "/ipam/reseau", url.Values{"csrf": {trouver(t, reCSRF, cl2)}, "action": {"supprimer"}, "prefixe": {"192.168.40.0/24"}})
	if b.nbAudit("ipam_reseau_supprime") != 0 {
		t.Error("lecture : suppression acceptée")
	}
	// Suppression par l'administrateur.
	b.post(cl, "/ipam/reseau", url.Values{"csrf": {csrf}, "action": {"supprimer"}, "prefixe": {"192.168.40.0/24"}})
	if b.nbAudit("ipam_reseau_supprime") != 1 {
		t.Error("suppression non faite ou non auditée")
	}
	if code, _, _ := b.get(cl, "/ipam/subnet?p=192.168.40.0/24"); code != 404 {
		t.Errorf("sous-réseau supprimé encore servi : %d", code)
	}
}
