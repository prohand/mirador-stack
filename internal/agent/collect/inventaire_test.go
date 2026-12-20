// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Inventaire (SPEC § 248.3) : valeurs propres, bouche-trou écartés, relu
// une fois par heure seulement, rien sans fichiers.
func TestInventaire(t *testing.T) {
	r := t.TempDir()
	ecrire := func(chemin, texte string) {
		t.Helper()
		p := filepath.Join(r, chemin)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(texte), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for f, v := range map[string]string{"sys_vendor": "Dell Inc.\n", "product_name": "PowerEdge R720\n", "chassis_type": "23\n",
		"board_vendor": "Dell Inc.\n", "board_name": "To Be Filled By O.E.M.\n", "bios_vendor": "Dell Inc.\n", "bios_version": "2.9.0\n", "bios_date": "12/06/2019\n"} {
		ecrire("sys/class/dmi/id/"+f, v)
	}
	ecrire("etc/os-release", "PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nNAME=\"Debian GNU/Linux\"\nVERSION_ID=\"12\"\nVERSION_CODENAME=bookworm\nID=debian\n")
	ecrire("proc/cpuinfo", "processor\t: 0\nvendor_id\t: GenuineIntel\nmodel name\t: Intel(R) Xeon(R) CPU E5-2650 v2 @ 2.60GHz\n\nprocessor\t: 1\nmodel name\t: autre\n")
	inv := NewInventaire(filepath.Join(r, "sys"), filepath.Join(r, "proc"), filepath.Join(r, "etc"), false)
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	inv.maintenant = func() time.Time { return t0 }
	b := metrics.NewBatch(16, nil)
	if err := inv.Collecter(b); err != nil {
		t.Fatal(err)
	}
	vals := map[string]map[string]string{}
	for _, s := range b.Samples {
		m := map[string]string{}
		for i := 0; i < s.N; i++ {
			m[s.Labels[i].Name] = s.Labels[i].Value
		}
		vals[s.Name] = m
	}
	if d := vals["node_dmi_info"]; d["product_name"] != "PowerEdge R720" || d["board_name"] != "" || d["chassis_type"] != "23" || d["bios_version"] != "2.9.0" {
		t.Errorf("dmi : %v", d)
	}
	if o := vals["node_os_info"]; o["id"] != "debian" || o["version_id"] != "12" || o["pretty_name"] != "Debian GNU/Linux 12 (bookworm)" || o["version_codename"] != "bookworm" {
		t.Errorf("os : %v", o)
	}
	if c := vals["node_cpu_info"]; c["model_name"] != "Intel(R) Xeon(R) CPU E5-2650 v2 @ 2.60GHz" || c["vendor"] != "GenuineIntel" {
		t.Errorf("cpu : %v", c)
	}
	// Relu au plus une fois par heure : un fichier changé n'est vu qu'après.
	ecrire("sys/class/dmi/id/bios_version", "2.10.0\n")
	inv.maintenant = func() time.Time { return t0.Add(30 * time.Minute) }
	b = metrics.NewBatch(16, nil)
	_ = inv.Collecter(b)
	for _, s := range b.Samples {
		if s.Name == "node_dmi_info" && s.Labels[6].Value != "2.9.0" {
			t.Error("relu avant l'heure")
		}
	}
	// Rien du tout (ARM sans DMI, conteneur) : aucune série, pas d'erreur.
	vide := NewInventaire(filepath.Join(r, "x"), filepath.Join(r, "x"), filepath.Join(r, "x"), true)
	b = metrics.NewBatch(16, nil)
	if err := vide.Collecter(b); err != nil || b.Len() != 0 {
		t.Errorf("sans fichiers : %d série(s), %v", b.Len(), err)
	}
}

func BenchmarkInventaire(b *testing.B) {
	inv := NewInventaire("/sys", "/proc", "/etc", false)
	lot := metrics.NewBatch(16, nil)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		lot.Reset(0)
		_ = inv.Collecter(lot)
	}
}

// Lecture complète (une fois par heure) : /sys/class/dmi, os-release, cpuinfo.
func BenchmarkInventaireLecture(b *testing.B) {
	inv := NewInventaire("/sys", "/proc", "/etc", false)
	lot := metrics.NewBatch(16, nil)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		inv.lu = time.Time{}
		lot.Reset(0)
		_ = inv.Collecter(lot)
	}
}
