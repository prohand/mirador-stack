// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"
)

// Bloc « Cluster Proxmox » de la fiche (SPEC § 408) et ligne « Mise à
// l'heure » (SPEC § 410).
func TestFicheCluster(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "pve1", "seul", "autre")
	s := func(v float64, nom string, etq ...string) serieTest {
		return serieTest{append([]string{"__name__", nom, "instance", "pve1"}, etq...), constante(v)}
	}
	hier := float64(b.h.maintenant().Add(-26 * time.Hour).Unix())
	b.metriquesSimulees(t, []serieTest{
		s(1, "mirador_pve_cluster_info", "cluster", "maison", "noeud", "pve1"),
		s(1, "mirador_pve_cluster_quorum", "cluster", "maison"),
		s(1, "mirador_pve_noeud_en_ligne", "cluster", "maison", "noeud", "pve2"),
		s(0, "mirador_pve_noeud_en_ligne", "cluster", "maison", "noeud", "pve3"),
		s(0, "mirador_pve_replication_echecs", "id", "9", "cible", "pve2"),
		s(hier, "mirador_pve_replication_timestamp_seconds", "id", "9", "cible", "pve2"),
		s(4, "mirador_pve_replication_echecs", "id", "100", "cible", "pve3"),
		s(1, "mirador_pve_invite_info", "id", "100", "type", "qemu", "nom", "web", "noeud", "pve1"),
		s(1, "node_os_info", "pretty_name", "Debian 13"),
		s(0, "mirador_heure_synchronisee"),
		// Nœud seul avec une réplication gardée : pas de « quorum perdu ».
		{[]string{"__name__", "mirador_pve_replication_echecs", "instance", "seul", "id", "5", "cible", "pve2"}, constante(0)},
	})
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/machines/pve1")
	pageContient(t, corps, []string{`id="cluster"`, "Cluster Proxmox", "quorum présent", "3 nœuds", "2 réplications", "<strong>maison</strong>",
		`<strong>100</strong> <span class="doux">web</span>`, "4 essais ratés", "hors ligne", "Mise à l'heure", "arrêtée",
		`title="2 problèmes dans le cluster Proxmox"`}, []string{"quorum perdu"})
	if strings.Index(corps, "<strong>100</strong>") > strings.Index(corps, "<strong>9</strong>") {
		t.Error("la réplication en échec doit venir en premier")
	}
	_, corps, _ = b.get(cl, "/machines/seul")
	pageContient(t, corps, []string{"Réplications Proxmox", "pas encore faite"}, []string{"quorum", "Cluster Proxmox"})
	if _, corps, _ := b.get(cl, "/machines/autre"); strings.Contains(corps, `id="cluster"`) {
		t.Error("bloc sur une machine sans Proxmox")
	}
}
