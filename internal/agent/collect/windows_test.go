// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package collect

// Essais réels des collecteurs Windows : lancés par la CI sur un runner
// Windows (aucun Windows dans l'environnement de développement).

import (
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// valeurs : séries d'un lot, par nom, avec leurs étiquettes.
func valeurs(b *metrics.Batch) map[string][]map[string]string {
	out := map[string][]map[string]string{}
	for i := range b.Samples {
		s := &b.Samples[i]
		l := map[string]string{}
		for _, e := range s.Labels[:s.N] {
			l[e.Name] = e.Value
		}
		out[s.Name] = append(out[s.Name], l)
	}
	return out
}

func TestCollecteursWindowsReels(t *testing.T) {
	cs := []Collecteur{NewCPUWindows(), NewMemoireWindows(), NewVolumesWindows(), NewReseauWindows(), NewUname(), NewServicesWindows(), NewProtectionWindows()}
	b := metrics.NewBatch(4096, nil)
	for _, c := range cs {
		// Deux passages : le second utilise les caches (services, volumes).
		for i := 0; i < 2; i++ {
			if err := c.Collecter(b); err != nil {
				t.Errorf("%s : %v", c.Nom(), err)
			}
		}
	}
	v := valeurs(b)
	for _, nom := range []string{"node_cpu_seconds_total", "node_boot_time_seconds", "node_memory_MemTotal_bytes",
		"node_memory_MemAvailable_bytes", "windows_memory_commit_limit_bytes", "node_filesystem_size_bytes",
		"node_filesystem_avail_bytes", "node_network_receive_bytes_total", "node_uname_info", "node_time_seconds",
		"windows_service_running"} {
		if len(v[nom]) == 0 {
			t.Errorf("%s absent", nom)
		}
	}
	if u := v["node_uname_info"]; len(u) > 0 && (u[0]["sysname"] != "Windows" || u[0]["release"] == "" || u[0]["machine"] == "") {
		t.Errorf("node_uname_info : %v", u[0])
	}
	c := false
	for _, l := range v["node_filesystem_size_bytes"] {
		c = c || l["mountpoint"] == "C:"
	}
	if !c {
		t.Errorf("volume C: absent : %v", v["node_filesystem_size_bytes"])
	}
	eventlog := false
	for _, l := range v["windows_service_running"] {
		eventlog = eventlog || l["name"] == "EventLog"
	}
	if !eventlog || len(v["windows_service_running"]) < 40 {
		t.Errorf("services : %d, EventLog vu %v", len(v["windows_service_running"]), eventlog)
	}
	// Antivirus et disque chiffré : un Windows Server répond aussi (Defender).
	t.Logf("antivirus %v, signatures %v, disque chiffré %v", v["mirador_windows_antivirus_ok"],
		v["mirador_windows_antivirus_signatures_timestamp_seconds"], v["mirador_windows_disque_chiffre"])
	if len(v["mirador_windows_antivirus_ok"]) == 0 {
		t.Error("état de l'antivirus absent")
	}
	t.Logf("%d séries (2 passages), uname %v", b.Len(), v["node_uname_info"])
}

// BenchmarkCollecteursWindows : coût d'un passage complet (mesure de la CI).
func BenchmarkCollecteursWindows(b *testing.B) {
	cs := []Collecteur{NewCPUWindows(), NewMemoireWindows(), NewVolumesWindows(), NewReseauWindows(), NewUname(), NewServicesWindows(), NewProtectionWindows()}
	lot := metrics.NewBatch(4096, nil)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		lot.Reset(0)
		for _, c := range cs {
			_ = c.Collecter(lot)
		}
	}
}

// Mise à l'heure (SPEC § 426) : vrais réglages et vrai journal du runner.
func TestHeureWindowsReelle(t *testing.T) {
	r, err := lireHeureWindows()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", r)
	if r.Service != "w32time" || (r.EtatConnu && r.OK && r.Serveur == "") {
		t.Errorf("relevé incomplet : %+v", r)
	}
}

func TestMaterielWindowsReel(t *testing.T) {
	dmi, cpu := materielWindows(texteRegistre, nombreRegistre)
	t.Logf("%v %v", dmi, cpu)
	if dmi == nil || cpu == nil {
		t.Error("matériel illisible")
	}
}

func BenchmarkMaterielWindows(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = materielWindows(texteRegistre, nombreRegistre)
	}
}

func BenchmarkHeureWindows(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = lireHeureWindows()
	}
}
