// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/taches"
)

// SPEC § 238 (retours du 18/12) : sauvegarde PBS d'un CT supprimé masquée,
// « Ignorer » une sauvegarde détectée, machines sauvegardées à la main
// (fw, nas : export de la configuration) avec rappel.
func TestSauvegardesManuellesEtIgnorees(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for _, x := range []string{
		`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('pbs1', 'approuvee', 'agent', '', 1, 1)`,
		`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('fw', 'approuvee', 'agent', 'Ous', 1, 1)`,
	} {
		if _, err := b.c.db.Exec(x); err != nil {
			t.Fatal(err)
		}
	}
	vieux := float64(m.Add(-23 * 24 * time.Hour).Unix())
	recent := float64(m.Add(-2 * time.Hour).Unix())
	et := func(nom string, l ...string) []string { return append([]string{"__name__", nom, "job", "node"}, l...) }
	b.metriquesSimulees(t, []serieTest{
		// CT 107 supprimé (absent de l'inventaire), dernière sauvegarde il y a 23 j.
		{et("mirador_tache_fin_timestamp_seconds", "instance", "pbs1", "source", "pbs", "tache", "backup NasOullins:ct-107"), constante(vieux)},
		{et("mirador_tache_code", "instance", "pbs1", "source", "pbs", "tache", "backup NasOullins:ct-107"), constante(1)},
		// CT 105 existe toujours : gardé, même ancien.
		{et("mirador_tache_fin_timestamp_seconds", "instance", "pbs1", "source", "pbs", "tache", "backup NasOullins:ct-105"), constante(vieux)},
		{et("mirador_tache_code", "instance", "pbs1", "source", "pbs", "tache", "backup NasOullins:ct-105"), constante(0)},
		// VM 300 inconnue mais sauvegardée il y a 2 h (autre Proxmox) : gardée.
		{et("mirador_tache_fin_timestamp_seconds", "instance", "pbs1", "source", "pbs", "tache", `backup s3\x2doffsite:vm-300`), constante(recent)},
		{et("mirador_tache_code", "instance", "pbs1", "source", "pbs", "tache", `backup s3\x2doffsite:vm-300`), constante(0)},
		{et("mirador_pve_invite_info", "instance", "pve1", "id", "105", "type", "lxc", "nom", "dns", "noeud", "pve1"), constante(1)},
	})
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, page, _ := b.get(c, "/backups")
	if strings.Contains(page, "ct-107") || !strings.Contains(page, "ct-105") || !strings.Contains(page, "vm-300") {
		t.Errorf("détectées : ct-107 masquée, ct-105 et vm-300 gardées :\n%s", extrait(page, "proposees"))
	}
	if !strings.Contains(page, "Masquées, VM ou CT supprimés : 1 ") {
		t.Errorf("compte des masquées absent :\n%s", extrait(page, "masquée"))
	}
	if !strings.Contains(page, "<strong>fw</strong></a></td><td>Ous") {
		t.Fatalf("fw attendue sans sauvegarde :\n%s", extrait(page, "Machines sans"))
	}
	ctx := context.Background()
	csrf := b.csrf(c, "/backups")

	// « Ignorer » ct-105 (code 2FA demandé, mode administration du banc).
	b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"ignorer_proposee"}, "nom": {"backup NasOullins:ct-105"},
		"source": {"pbs"}, "machine": {"pbs1"}})
	if _, page, _ = b.get(c, "/backups"); strings.Contains(page, "<strong>CT 105") || !strings.Contains(page, "1 sauvegarde ignorée") {
		t.Errorf("ignorée : encore proposée ou pas listée :\n%s", extrait(page, "ignorée"))
	}
	cle := ""
	for k := range b.c.lireCouverture(ctx).Ignorees {
		cle = k
	}
	b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"reprendre_proposee"}, "cle": {cle}})
	if _, page, _ = b.get(c, "/backups"); !strings.Contains(page, "<strong>CT 105") {
		t.Error("« Proposer à nouveau » ignoré")
	}

	// fw : sauvegarde manuelle tous les 90 jours, pas encore notée.
	b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"manuelle_machine"}, "machine": {"fw"}, "quoi": {"configuration OPNsense"}, "jours": {"90"}})
	_, page, _ = b.get(c, "/backups")
	if strings.Contains(page, "<strong>fw</strong></a></td><td>Ous") || !strings.Contains(page, "Sauvegardes manuelles (1)") ||
		!strings.Contains(page, "jamais notée") || !strings.Contains(page, "1 à refaire") {
		t.Errorf("sauvegarde manuelle :\n%s", extrait(page, "manuelles"))
	}
	if txt := b.c.texteRapportSauv(ctx, m); !strings.Contains(txt, "Sauvegarde manuelle à refaire : 1 (fw · configuration OPNsense)") {
		t.Errorf("rapport :\n%s", txt)
	}
	// « Sauvegardé aujourd'hui » : OK, plus dans le rapport.
	b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"manuelle_faite"}, "machine": {"fw"}})
	if _, page, _ = b.get(c, "/backups"); strings.Contains(page, "à refaire") || !strings.Contains(page, "tous les 90 jours") {
		t.Errorf("après « Sauvegardé aujourd'hui » :\n%s", extrait(page, "manuelles"))
	}
	if txt := b.c.texteRapportSauv(ctx, m); strings.Contains(txt, "fw") {
		t.Errorf("rapport : fw encore à refaire :\n%s", txt)
	}
	// Délai dépassé : de nouveau à refaire.
	if v := manuellesVue(b.c.lireCouverture(ctx), nil, m.Add(91*24*time.Hour)); len(v) != 1 || !v[0].ARefaire {
		t.Errorf("91 jours après : %+v", v)
	}
	// Délai invalide refusé.
	b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"manuelle_machine"}, "machine": {"fw"}, "jours": {"0"}})
	if b.c.lireCouverture(ctx).Manuelles["fw"].Jours != 90 {
		t.Error("délai de 0 jour accepté")
	}
	// Retirer : fw revient dans « sans sauvegarde ».
	b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"manuelle_retirer"}, "machine": {"fw"}})
	if _, page, _ = b.get(c, "/backups"); !strings.Contains(page, "<strong>fw</strong></a></td><td>Ous") || strings.Contains(page, "Sauvegardes manuelles") {
		t.Error("retirer : fw pas revenue sans sauvegarde")
	}
}

func TestInviteSupprime(t *testing.T) {
	m := time.Unix(1_800_000_000, 0)
	// pve1 et pve2 : un cluster ; seul : un Proxmox à part ; muet : sa liste n'est pas lue.
	inv := invitesPVE{par: map[string]map[string]inviteVu{"pve1": {"105": {"ct", "web"}}, "pve2": {"106": {"vm", "bdd"}}, "seul": {"300": {"vm", "nas"}}},
		cluster: map[string]string{"pve1": "maison", "pve2": "maison"},
		tous:    map[string][]inviteVu{"105": {{"ct", "web"}}, "106": {{"vm", "bdd"}}, "300": {{"vm", "nas"}}}}
	vieux := m.Add(-48 * time.Hour)
	for _, c := range []struct {
		source, machine, nom string
		fin                  time.Time
		inv                  invitesPVE
		attendu              bool
	}{
		{"pbs", "pbs", "backup principal:ct-107", vieux, inv, true},
		{"pbs", "pbs", "backup principal:ct-105", vieux, inv, false},
		{"pbs", "pbs", "backup principal:ct-107", m.Add(-time.Hour), inv, false}, // récente : gardée
		{"pbs", "pbs", `backup s3\x2doffsite:vm-107`, vieux, inv, true},
		{"pbs", "pbs", "backup principal:ct/107", vieux, inv, true},
		{"pbs", "pbs", "backup principal:equipe:ct-107", vieux, inv, true}, // espace de noms
		{"pbs", "pbs", "backup principal:host-nas", vieux, inv, false},
		{"pbs", "pbs", "backup principal:ct-107", vieux, invitesPVE{}, false}, // pas d'inventaire
		{"pbs", "pbs", "garbage_collection principal", vieux, inv, false},
		// Proxmox VE (retour du 02/01) : ses VM et celles de son cluster.
		{"pve", "pve1", "vzdump 109", vieux, inv, true},
		{"pve", "pve1", "vzdump 109", m.Add(-time.Hour), inv, false},
		{"pve", "pve1", "vzdump 105", vieux, inv, false},
		{"pve", "pve1", "vzdump 106", vieux, inv, false}, // partie sur l'autre nœud
		{"pve", "pve1", "vzdump 300", vieux, inv, true},  // ce numéro est à un autre Proxmox
		{"pve", "muet", "vzdump 300", vieux, inv, false}, // liste pas lue : dans le doute, gardée
		{"pve", "pve1", "vzdump", vieux, inv, false},
	} {
		d := &taches.Detectee{Machine: c.machine, Source: c.source, Nom: c.nom, Releve: taches.Releve{Fin: c.fin}}
		if got := inviteSupprime(d, c.inv, m); got != c.attendu {
			t.Errorf("%s, %s : %v, attendu %v", c.machine, c.nom, got, c.attendu)
		}
	}
}
