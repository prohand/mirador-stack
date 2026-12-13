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

// Hôtes VMware dans l'interface (SPEC § 214.8) : ajout, mot de passe
// chiffré jamais réaffiché, gardé seulement si rien d'important ne
// change, épinglage du certificat vu par le collecteur, retrait.
func TestVSphereInterface(t *testing.T) {
	const mdp = "motdepasse-esxi-de-test" // #nosec G101 -- faux mot de passe de test
	empreinte := strings.Repeat("cd", 32)
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "up", "instance", "esxi-1", "job", "vsphere"}, constante(1)},
		{[]string{"__name__", "mirador_vsphere_certificat_info", "instance", "esxi-1", "job", "vsphere", "empreinte", empreinte}, constante(1)},
		{[]string{"__name__", "mirador_vsphere_info", "instance", "esxi-1", "job", "vsphere", "produit", "VMware ESXi 8.0.2 build-21997540", "api", "HostAgent"}, constante(1)},
		{[]string{"__name__", "mirador_invite_info", "instance", "esxi-1", "job", "vsphere", "plateforme", "esxi", "id", "564d1", "type", "vm", "nom", "web"}, constante(1)},
		{[]string{"__name__", "mirador_invite_info", "instance", "esxi-1", "job", "vsphere", "plateforme", "esxi", "id", "564d2", "type", "vm", "nom", "bdd"}, constante(1)},
	})
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/machines")
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, capacites) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 'collecteur,sondes'),
		('esxi-1', 'approuvee', 'equipement', 1, '')`); err != nil {
		t.Fatal(err)
	}
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idE, _ := flotte.IDMachine(ctx, b.c.db, "esxi-1")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idE, "admin", time.Now())
	b.h.avancer(31 * time.Second)
	f := url.Values{"csrf": {csrf}, "action": {"vsphere"}, "machine": {"esxi-1"},
		"adresse": {"192.168.1.30"}, "utilisateur": {"lecture"}, "mot_de_passe": {mdp}, "code": {b.code(secret)}}
	// Collecteur qui n'annonce pas « vsphere » : refusé, carte prévenue.
	b.post(c, "/machines/collecteur-lan", f)
	if doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"vsphere"`) {
		t.Fatalf("hôte posé sur un ancien collecteur : %s", doc)
	}
	_, corps, _ := b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(corps, `id="vsphere"`) || !strings.Contains(corps, "ne connaît pas encore les hôtes VMware") {
		t.Error("carte absente ou collecteur trop ancien non signalé")
	}
	_, _ = b.c.db.Exec(`UPDATE machines SET capacites = 'collecteur,sondes,vsphere' WHERE id = ?`, idC)
	f.Del("code")
	b.post(c, "/machines/collecteur-lan", f)
	doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idC)
	if !strings.Contains(string(doc), `"adresse":"https://192.168.1.30"`) || strings.Contains(string(doc), mdp) ||
		!strings.Contains(string(doc), `"mot_de_passe":"chiffre:v1:`) {
		t.Fatalf("hôte en base : %s", doc)
	}
	_, corps, _ = b.get(c, "/machines/collecteur-lan")
	for _, attendu := range []string{"<code>https://192.168.1.30</code>", "Certificat non vérifié", "Épingler ce certificat", "VMware ESXi 8.0.2", "2 VM"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	if strings.Contains(corps, mdp) || strings.Contains(corps, "chiffre:v1:") {
		t.Error("mot de passe affiché")
	}
	// Modification sans mot de passe, même adresse : l'ancien est gardé.
	f.Set("mot_de_passe", "")
	f.Set("intervalle", "5m")
	b.post(c, "/machines/collecteur-lan", f)
	cfg, _ := flotte.ConfigEffective(ctx, b.c.db, idC)
	if vs := cfg.Collecteur.VSphere; len(vs) != 1 || time.Duration(vs[0].Intervalle) != 5*time.Minute || !strings.HasPrefix(vs[0].MotDePasse, "chiffre:v1:") {
		t.Fatalf("modification sans mot de passe : %+v", vs)
	}
	// Adresse changée sans le ressaisir : refusé.
	f.Set("adresse", "https://192.168.1.99")
	b.post(c, "/machines/collecteur-lan", f)
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.VSphere[0].Adresse != "https://192.168.1.30" {
		t.Fatalf("adresse changée avec l'ancien mot de passe : %+v", cfg.Collecteur.VSphere[0])
	}
	// Adresse publique : refusée, mot de passe jamais recopié.
	f.Set("adresse", "https://8.8.8.8")
	f.Set("mot_de_passe", "autre-secret-a-ne-pas-afficher")
	_, corps, _ = b.post(c, "/machines/collecteur-lan", f)
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.VSphere[0].Adresse != "https://192.168.1.30" || strings.Contains(corps, "autre-secret") {
		t.Fatalf("adresse publique acceptée ou mot de passe recopié : %+v", cfg.Collecteur.VSphere[0])
	}
	// Épingler : l'empreinte vient des métriques, pas du formulaire.
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"vsphere_epingler"}, "machine": {"esxi-1"}, "empreinte": {strings.Repeat("0", 64)}})
	if cfg, _ = flotte.ConfigEffective(ctx, b.c.db, idC); cfg.Collecteur.VSphere[0].Empreinte != empreinte {
		t.Fatalf("épinglage : %q", cfg.Collecteur.VSphere[0].Empreinte)
	}
	// Retrait : clé retirée.
	b.post(c, "/machines/collecteur-lan", url.Values{"csrf": {csrf}, "action": {"vsphere_retirer"}, "machine": {"esxi-1"}})
	if doc, _, _ = flotte.ConfigMachine(ctx, b.c.db, idC); strings.Contains(string(doc), `"vsphere"`) {
		t.Fatalf("clé vsphere restée : %s", doc)
	}
}

// Motifs d'échec vSphere : tous traduits.
func TestTextesMotifsVSphere(t *testing.T) {
	for m, s := range textesMotifsVSphere {
		if i18n.T(i18n.EN, s) == s {
			t.Errorf("%s : pas traduit en anglais", m)
		}
	}
}
