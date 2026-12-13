// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// seriesLot : « nom{id=…} » → valeur (étiquette id seule, plus plateforme et
// nom pour mirador_invite_info).
func seriesLot(b *metrics.Batch) map[string]float64 {
	out := map[string]float64{}
	for _, s := range b.Samples {
		var parts []string
		for _, l := range s.Labels[:s.N] {
			if l.Name == "id" || (s.Name == "mirador_invite_info" && (l.Name == "plateforme" || l.Name == "nom" || l.Name == "type" || l.Name == "systeme")) {
				parts = append(parts, l.Name+"="+l.Value)
			}
		}
		out[s.Name+"{"+strings.Join(parts, ",")+"}"] = s.Value
	}
	return out
}

func TestMachineLibvirt(t *testing.T) {
	for nom, attendu := range map[string]string{
		"web-01":                "qemu-3-web-01",
		"web_01.maison.lan":     "qemu-3-web01.maison.lan",
		"--a..b--":              "qemu-3-a.b",
		"été":                   "qemu-3-t",
		strings.Repeat("x", 80): "qemu-3-" + strings.Repeat("x", 57),
	} {
		if g := machineLibvirt("3", nom); g != attendu {
			t.Errorf("machineLibvirt(%q) = %q, attendu %q", nom, g, attendu)
		}
	}
	if desechapperSystemd(`qemu\x2d3\x2dweb\x2d01`) != "qemu-3-web-01" || desechapperSystemd(`a\x2`) != `a\x2` {
		t.Error("desechapperSystemd")
	}
	if n, ok := nomQemu("qemu-12-web"); !ok || n != "web" {
		t.Error("nomQemu")
	}
	if _, ok := nomQemu("qemu-x-web"); ok {
		t.Error("nomQemu accepte un numéro faux")
	}
}

func TestHyperviseurs(t *testing.T) {
	sys := t.TempDir()
	fs := t.TempDir()
	if HyperviseursPresents(fs, sys) {
		t.Fatal("hyperviseur détecté sans rien")
	}
	ecrireArbre(t, sys, map[string]string{
		// libvirt : VM « web_01.maison.lan » (nom changé par libvirt pour systemd).
		`fs/cgroup/machine.slice/machine-qemu\x2d3\x2dweb01.maison.lan.scope/cpu.stat`:       "usage_usec 10000000\n",
		`fs/cgroup/machine.slice/machine-qemu\x2d3\x2dweb01.maison.lan.scope/memory.current`: "2147483648\n",
		`fs/cgroup/machine.slice/machine-qemu\x2d3\x2dweb01.maison.lan.scope/memory.stat`:    "anon 1\ninactive_file 1073741824\n",
		// VM créée depuis le dernier passage de l'assistant : nom du cgroup.
		`fs/cgroup/machine.slice/machine-qemu\x2d4\x2dneuve.scope/cpu.stat`: "usage_usec 0\n",
		// nspawn (service) avec limites ; nspawn lancé à la main (scope).
		`fs/cgroup/machine.slice/systemd-nspawn@debian\x2d12.service/cpu.stat`:       "usage_usec 5000000\n",
		`fs/cgroup/machine.slice/systemd-nspawn@debian\x2d12.service/cpu.max`:        "50000 100000\n",
		`fs/cgroup/machine.slice/systemd-nspawn@debian\x2d12.service/memory.max`:     "536870912\n",
		`fs/cgroup/machine.slice/systemd-nspawn@debian\x2d12.service/memory.current`: "1000\n",
		`fs/cgroup/machine.slice/machine-essai.scope/cpu.stat`:                       "usage_usec 1\n",
		`fs/cgroup/machine.slice/machine-essai.scope/memory.max`:                     "max\n",
		// LXC de libvirt : ignoré.
		`fs/cgroup/machine.slice/machine-lxc\x2d77\x2dvieux.scope/cpu.stat`: "usage_usec 1\n",
		// Incus : conteneur du projet par défaut et d'un projet « labo ».
		"fs/cgroup/lxc.payload.web/cpu.stat":                   "usage_usec 2000000\n",
		"fs/cgroup/lxc.payload.labo_db/cpu.stat":               "usage_usec 1\n",
		"fs/cgroup/lxc.monitor.web/cpu.stat":                   "usage_usec 1\n",
		"fs/cgroup/lxc.payload.solo/cpu.stat":                  "usage_usec 1\n",
		"fs/cgroup/system.slice/cron.service/x":                "",
		"fs/cgroup/machine/qemu-9-vieux.libvirt-qemu/cpu.stat": "usage_usec 1\n",
	})
	if !HyperviseursPresents(fs, sys) {
		t.Fatal("hyperviseur non détecté")
	}
	h := NewHyperviseurs(sys)
	h.ncpu = 8
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	h.maintenant = func() time.Time { return t0 }
	ancien := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	liste := []racine.InviteHV{
		{Plateforme: "libvirt", Nom: "web_01.maison.lan", Type: "vm", EnMarche: true, Coeurs: 2, MemoireMax: 4 << 30,
			Systeme: "debian 12", Instantanes: 2, PlusAncien: ancien},
		{Plateforme: "libvirt", Nom: "win11", Type: "vm", Coeurs: 4, MemoireMax: 8 << 30},
		{Plateforme: "incus", Nom: "web", Type: "ct", EnMarche: true, Coeurs: 1},
		{Plateforme: "incus", Nom: "db", Projet: "labo", Type: "ct", EnMarche: true},
		{Plateforme: "incus", Nom: "vm1", Type: "vm", EnMarche: true, Memoire: 3 << 30},
		{Plateforme: "nspawn", Nom: "debian-12", Type: "ct"},
		{Plateforme: "nspawn", Nom: "arret", Type: "ct"},
	}
	h.Racine = func() []racine.InviteHV { return liste }

	b := metrics.NewBatch(256, nil)
	if err := h.Collecter(b); err != nil {
		t.Fatal(err)
	}
	s := seriesLot(b)
	for cle, v := range map[string]float64{
		"mirador_invite_info{plateforme=libvirt,id=web_01.maison.lan,type=vm,nom=web_01.maison.lan,systeme=debian 12}": 1,
		"mirador_invite_en_marche{id=web_01.maison.lan}":                                                               1,
		"mirador_invite_coeurs{id=web_01.maison.lan}":                                                                  2,
		"mirador_invite_memoire_max_octets{id=web_01.maison.lan}":                                                      4 << 30,
		"mirador_invite_memoire_octets{id=web_01.maison.lan}":                                                          1 << 30,
		"mirador_invite_instantanes{id=web_01.maison.lan}":                                                             2,
		"mirador_invite_instantane_plus_ancien_horodatage{id=web_01.maison.lan}":                                       float64(ancien.Unix()),
		// VM arrêtée : listée, pas de mesure.
		"mirador_invite_en_marche{id=win11}":   0,
		"mirador_invite_instantanes{id=win11}": 0,
		// Incus : projet dans l'identifiant ; VM sans cgroup : mémoire de l'API.
		"mirador_invite_info{plateforme=incus,id=labo/db,type=ct,nom=db,systeme=}": 1,
		"mirador_invite_en_marche{id=labo/db}":                                     1,
		"mirador_invite_memoire_octets{id=vm1}":                                    3 << 30,
		"mirador_invite_en_marche{id=vm1}":                                         1,
		// nspawn : limites du cgroup ; arrêté : listé.
		"mirador_invite_coeurs{id=debian-12}":             0.5,
		"mirador_invite_memoire_max_octets{id=debian-12}": 512 << 20,
		"mirador_invite_en_marche{id=arret}":              0,
		// Inconnus de l'assistant : nom du cgroup.
		"mirador_invite_info{plateforme=libvirt,id=neuve,type=vm,nom=neuve,systeme=}": 1,
		"mirador_invite_info{plateforme=nspawn,id=essai,type=ct,nom=essai,systeme=}":  1,
		"mirador_invite_info{plateforme=lxc,id=solo,type=ct,nom=solo,systeme=}":       1,
		"mirador_invite_info{plateforme=libvirt,id=vieux,type=vm,nom=vieux,systeme=}": 1,
	} {
		if g, ok := s[cle]; !ok || g != v {
			t.Errorf("%s = %v (présent %v), attendu %v", cle, g, ok, v)
		}
	}
	for _, absent := range []string{
		"mirador_invite_cpu_ratio{id=web_01.maison.lan}",                      // premier passage : pas de ratio
		"mirador_invite_instantanes{id=neuve}",                                // inconnu de l'assistant : instantanés inconnus
		"mirador_invite_instantanes{id=debian-12}",                            // nspawn : pas d'instantanés
		"mirador_invite_memoire_max_octets{id=essai}",                         // « max » : pas de limite
		"mirador_invite_info{plateforme=lxc,id=web,type=ct,nom=web,systeme=}", // rapproché d'Incus
	} {
		if _, ok := s[absent]; ok {
			t.Errorf("%s présent", absent)
		}
	}
	for cle := range s {
		if strings.Contains(cle, "vieux") && strings.Contains(cle, "lxc") || strings.Contains(cle, "monitor") {
			t.Errorf("série en trop : %s", cle)
		}
	}
	if !h.VuInvites() {
		t.Error("VuInvites")
	}

	// Une minute plus tard : 30 s de processeur pour 2 cœurs → 25 %.
	ecrireArbre(t, sys, map[string]string{
		`fs/cgroup/machine.slice/machine-qemu\x2d3\x2dweb01.maison.lan.scope/cpu.stat`: "usage_usec 40000000\n",
		`fs/cgroup/machine.slice/systemd-nspawn@debian\x2d12.service/cpu.stat`:         "usage_usec 5000000\n",
		"fs/cgroup/lxc.payload.solo/cpu.stat":                                          "usage_usec 48000001\n",
	})
	h.maintenant = func() time.Time { return t0.Add(time.Minute) }
	b.Reset(0)
	if err := h.Collecter(b); err != nil {
		t.Fatal(err)
	}
	s = seriesLot(b)
	if g := s["mirador_invite_cpu_ratio{id=web_01.maison.lan}"]; g != 0.25 {
		t.Errorf("ratio web : %v", g)
	}
	if g := s["mirador_invite_cpu_ratio{id=debian-12}"]; g != 0 {
		t.Errorf("ratio nspawn : %v", g)
	}
	// Sans limite : rapporté aux 8 cœurs de l'hôte (48 s / 60 s / 8 = 10 %).
	if g := s["mirador_invite_cpu_ratio{id=solo}"]; g < 0.0999 || g > 0.1001 {
		t.Errorf("ratio solo : %v", g)
	}

	// Sans assistant : seulement les invités en marche, sans instantanés.
	h.Racine = func() []racine.InviteHV { return nil }
	b.Reset(0)
	_ = h.Collecter(b)
	s = seriesLot(b)
	if _, ok := s["mirador_invite_en_marche{id=win11}"]; ok {
		t.Error("VM arrêtée sans assistant")
	}
	if s["mirador_invite_info{plateforme=libvirt,id=web01.maison.lan,type=vm,nom=web01.maison.lan,systeme=}"] != 1 {
		t.Error("VM en marche sans assistant absente")
	}
	for cle := range s {
		if strings.HasPrefix(cle, "mirador_invite_instantanes") {
			t.Errorf("instantanés sans assistant : %s", cle)
		}
	}
}

// BenchmarkHyperviseurs : un passage avec 50 VM libvirt en marche et
// 50 conteneurs Incus, liste de l'assistant comprise (SPEC § 214.10).
func BenchmarkHyperviseurs(b *testing.B) {
	sys := b.TempDir()
	t := &testing.T{}
	fichiers := map[string]string{}
	var liste []racine.InviteHV
	for i := range 50 {
		n := "vm" + strconv.Itoa(i)
		d := `fs/cgroup/machine.slice/machine-qemu\x2d` + strconv.Itoa(i+1) + `\x2d` + n + ".scope/"
		fichiers[d+"cpu.stat"] = "usage_usec 123456789\nuser_usec 1\nsystem_usec 1\n"
		fichiers[d+"memory.current"] = "2147483648\n"
		fichiers[d+"memory.stat"] = "anon 1\nfile 2\ninactive_file 3\n"
		liste = append(liste, racine.InviteHV{Plateforme: "libvirt", Nom: n, Type: "vm", EnMarche: true, Coeurs: 2, MemoireMax: 4 << 30})
		c := "ct" + strconv.Itoa(i)
		fichiers["fs/cgroup/lxc.payload."+c+"/cpu.stat"] = "usage_usec 1000\n"
		fichiers["fs/cgroup/lxc.payload."+c+"/memory.current"] = "1000000\n"
		liste = append(liste, racine.InviteHV{Plateforme: "incus", Nom: c, Type: "ct", EnMarche: true, Instantanes: 1})
	}
	ecrireArbre(t, sys, fichiers)
	h := NewHyperviseurs(sys)
	h.Racine = func() []racine.InviteHV { return liste }
	lot := metrics.NewBatch(1024, nil)
	b.ReportAllocs()
	for b.Loop() {
		lot.Reset(0)
		_ = h.Collecter(lot)
	}
	b.ReportMetric(float64(lot.Len()), "points")
}
