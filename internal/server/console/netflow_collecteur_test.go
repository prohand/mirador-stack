// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
)

// NetFlow d'un collecteur (SPEC § 146) : réglé comme le syslog (carte de
// l'onglet « Collecte », configuration distante du collecteur), seulement
// pour un collecteur qui annonce la capacité « netflow ».
func TestNetFlowCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	_, _ = b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, capacites) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 'collecteur,sondes'),
		('fw', 'approuvee', 'agent', 1, ''), ('autre', 'approuvee', 'agent', 1, '')`)
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idF, _ := flotte.IDMachine(ctx, b.c.db, "fw")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idF, "admin", time.Now())
	csrf := b.csrf(c, "/machines")
	poster := func(v url.Values) {
		v.Set("csrf", csrf)
		b.post(c, "/machines/collecteur-lan", v)
	}
	netflow := func() (ecoute string, exportateurs []string) {
		cfg, err := flotte.ConfigEffective(ctx, b.c.db, idC)
		if err != nil || cfg.Collecteur == nil || cfg.Collecteur.NetFlow == nil {
			return "", nil
		}
		for _, e := range cfg.Collecteur.NetFlow.Exportateurs {
			exportateurs = append(exportateurs, e.Adresse+" "+e.Machine)
		}
		return cfg.Collecteur.NetFlow.Ecoute, exportateurs
	}

	// Collecteur trop ancien (pas de capacité « netflow ») : refusé.
	poster(url.Values{"action": {"netflow"}, "ecoute": {"192.168.1.10"}, "code": {b.code(secret)}})
	if e, _ := netflow(); e != "" {
		t.Fatal("NetFlow réglé sur un collecteur qui ne le connaît pas")
	}
	_, page, _ := b.get(c, "/machines/collecteur-lan")
	if !strings.Contains(page, "ne connaît pas encore le NetFlow") {
		t.Error("message « mettre à jour d'abord » absent")
	}
	_, _ = b.c.db.Exec(`UPDATE machines SET capacites = 'collecteur,sondes,netflow' WHERE id = ?`, idC)
	b.h.avancer(2 * time.Minute) // cache de la liste des machines

	// Exportateur avant l'écoute : refusé.
	poster(url.Values{"action": {"exportateur_ajouter"}, "exportateur_adresse": {"192.168.1.1"}, "machine": {"fw"}})
	if e, _ := netflow(); e != "" {
		t.Fatal("exportateur ajouté sans écoute")
	}
	// Écoute : port 2055 imposé ; adresse publique refusée.
	poster(url.Values{"action": {"netflow"}, "ecoute": {"203.0.113.5"}})
	if e, _ := netflow(); e != "" {
		t.Fatal("écoute publique acceptée")
	}
	poster(url.Values{"action": {"netflow"}, "ecoute": {"192.168.1.10:9999"}})
	poster(url.Values{"action": {"exportateur_ajouter"}, "exportateur_adresse": {"192.168.1.1"}, "machine": {"fw"}})
	poster(url.Values{"action": {"exportateur_ajouter"}, "exportateur_adresse": {"8.8.8.8"}, "machine": {"fw"}})        // publique
	poster(url.Values{"action": {"exportateur_ajouter"}, "exportateur_adresse": {"192.168.1.2"}, "machine": {"autre"}}) // non rattaché
	e, exps := netflow()
	if e != "192.168.1.10:2055" || len(exps) != 1 || exps[0] != "192.168.1.1 fw" {
		t.Fatalf("netflow : %q %v", e, exps)
	}
	// Nouvelle écoute : exportateurs gardés.
	poster(url.Values{"action": {"netflow"}, "ecoute_ip": {"192.168.1.11"}})
	if e, exps = netflow(); e != "192.168.1.11:2055" || len(exps) != 1 {
		t.Fatalf("après changement d'écoute : %q %v", e, exps)
	}
	_, page, _ = b.get(c, "/machines/collecteur-lan")
	for _, attendu := range []string{`id="netflow"`, `name="exportateur_adresse" value="192.168.1.1"`, `<code>192.168.1.11:2055</code>`} {
		if !strings.Contains(page, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	poster(url.Values{"action": {"exportateur_retirer"}, "exportateur_adresse": {"192.168.1.1"}})
	if _, exps = netflow(); len(exps) != 0 {
		t.Fatalf("exportateur non retiré : %v", exps)
	}
	poster(url.Values{"action": {"netflow_retirer"}})
	if e, _ = netflow(); e != "" {
		t.Fatal("NetFlow non arrêté")
	}
}
