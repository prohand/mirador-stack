// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"
)

// Bloc « Proxmox Backup Server » de la fiche (SPEC § 198) : place, groupes
// (en retard d'abord), nom de l'invité Proxmox, onglet signalé.
func TestFichePBS(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "pbs", "pve")
	m := b.h.maintenant()
	ts := func(d time.Duration) func(int) float64 { return constante(float64(m.Add(-d).Unix())) }
	s := func(f func(int) float64, etq ...string) serieTest {
		return serieTest{append([]string{"instance", "pbs", "datastore", "store1"}, etq...), f}
	}
	b.metriquesSimulees(t, []serieTest{
		s(constante(4<<40), "__name__", "mirador_pbs_datastore_octets", "type", "total"),
		s(constante(1<<40), "__name__", "mirador_pbs_datastore_octets", "type", "libre"),
		s(constante(3), "__name__", "mirador_pbs_datastore_groupes"),
		s(ts(10*time.Hour), "__name__", "mirador_pbs_groupe_derniere_timestamp_seconds", "ns", "", "groupe", "vm/100"),
		s(constante(12), "__name__", "mirador_pbs_groupe_instantanes", "ns", "", "groupe", "vm/100"),
		s(ts(48*time.Hour), "__name__", "mirador_pbs_groupe_derniere_timestamp_seconds", "ns", "", "groupe", "ct/105"),
		s(constante(7), "__name__", "mirador_pbs_groupe_instantanes", "ns", "", "groupe", "ct/105"),
		s(constante(1), "__name__", "mirador_pbs_groupe_info", "ns", "", "groupe", "ct/105", "notes", "dns interne"),
		s(ts(30*24*time.Hour), "__name__", "mirador_pbs_groupe_derniere_timestamp_seconds", "ns", "prod", "groupe", "vm/9"),
		s(constante(1), "__name__", "mirador_pbs_groupe_instantanes", "ns", "prod", "groupe", "vm/9"),
		{[]string{"__name__", "mirador_pve_invite_info", "instance", "pve", "id", "100", "type", "qemu", "nom", "web", "noeud", "pve"}, constante(1)},
		// Datastore sur S3, cache rempli à 95 % : jamais en rouge (retour du 17/12).
		{[]string{"__name__", "mirador_pbs_datastore_octets", "instance", "pbs", "datastore", "s3-offsite", "type", "total"}, constante(100 << 30)},
		{[]string{"__name__", "mirador_pbs_datastore_octets", "instance", "pbs", "datastore", "s3-offsite", "type", "libre"}, constante(5 << 30)},
		{[]string{"__name__", "mirador_pbs_datastore_s3", "instance", "pbs", "datastore", "s3-offsite"}, constante(1)},
	})
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/machines/pbs")
	for _, attendu := range []string{`id="pbs"`, "Proxmox Backup Server", "1 en retard", "3,0 To utilisés sur 4,0 To", "largeur-75",
		"<strong>vm/100</strong> <span class=\"doux\">web</span>", "dns interne", "espace de noms prod", "ancienne (groupe abandonné ?)",
		`title="1 sauvegarde PBS en retard">1</span>`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("fiche PBS : %q absent", attendu)
		}
	}
	if !strings.Contains(corps, `s3-offsite <span class="pastille" title=`) || !strings.Contains(corps, "cache local :") ||
		!strings.Contains(corps, `<div class="jauge"><i class="largeur-95">`) {
		t.Error("fiche PBS : datastore S3 sans « cache S3 » ou jauge en couleur")
	}
	// En retard (ct/105) d'abord, puis abandonné, OK à la fin… dans l'ordre
	// des états : retard, sans complète, abandonné, OK.
	i105, i9, i100 := strings.Index(corps, "<strong>ct/105"), strings.Index(corps, "<strong>vm/9"), strings.Index(corps, "<strong>vm/100")
	if !(i105 < i9 && i9 < i100) {
		t.Errorf("ordre : ct/105 %d, vm/9 %d, vm/100 %d", i105, i9, i100)
	}
	// Machine sans PBS : pas de bloc.
	if _, corps, _ := b.get(cl, "/machines/pve"); strings.Contains(corps, `id="pbs"`) {
		t.Error("bloc PBS sur une machine sans PBS")
	}
	if compareGroupes("vm/9", "vm/100") >= 0 || compareGroupes("ct/200", "vm/1") >= 0 || compareGroupes("host/b", "host/a") <= 0 {
		t.Error("tri des groupes")
	}
}
