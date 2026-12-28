// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// statsRealiste : réponse /containers/{id}/stats proche d'une vraie (cgroup
// v2, deux interfaces), champs inutiles compris : le décodeur doit les sauter.
const statsRealiste = `{"read":"2026-11-30T10:00:00.123456789Z","preread":"0001-01-01T00:00:00Z",
 "pids_stats":{"current":12,"limit":18446744073709551615},
 "blkio_stats":{"io_service_bytes_recursive":[{"major":8,"minor":0,"op":"read","value":1048576},{"major":8,"minor":0,"op":"write","value":2097152}]},
 "num_procs":0,"storage_stats":{},
 "cpu_stats":{"cpu_usage":{"total_usage":12500000000,"usage_in_kernelmode":2500000000,"usage_in_usermode":10000000000},
   "system_cpu_usage":987654321000000,"online_cpus":4,"throttling_data":{"periods":0,"throttled_periods":0,"throttled_time":0}},
 "precpu_stats":{"cpu_usage":{"total_usage":0,"usage_in_kernelmode":0,"usage_in_usermode":0},"throttling_data":{"periods":0,"throttled_periods":0,"throttled_time":0}},
 "memory_stats":{"usage":104857600,"limit":536870912,"stats":{"active_anon":0,"active_file":4096,"anon":52428800,
   "anon_thp":0,"file":41943040,"file_dirty":0,"file_mapped":8192,"file_writeback":0,"inactive_anon":52428800,
   "inactive_file":20971520,"kernel_stack":196608,"pgactivate":0,"pgdeactivate":0,"pgfault":123456,"pglazyfree":0,
   "pglazyfreed":0,"pgmajfault":12,"pgrefill":0,"pgscan":0,"pgsteal":0,"shmem":0,"slab":1048576,"slab_reclaimable":524288,
   "slab_unreclaimable":524288,"sock":0,"thp_collapse_alloc":0,"thp_fault_alloc":0,"unevictable":0,"workingset_activate":0,
   "workingset_nodereclaim":0,"workingset_refault":0}},
 "name":"/web","id":"aaaaaaaaaaaaaaaa",
 "networks":{"eth0":{"rx_bytes":1000,"rx_packets":10,"rx_errors":0,"rx_dropped":0,"tx_bytes":2000,"tx_packets":20,"tx_errors":0,"tx_dropped":0},
   "eth1":{"rx_bytes":300,"rx_packets":3,"rx_errors":0,"rx_dropped":0,"tx_bytes":400,"tx_packets":4,"tx_errors":0,"tx_dropped":0}}}`

// BenchmarkDecoderStats : décodage d'une réponse /stats (part du relevé
// Docker propre à l'agent, hors réseau et HTTP).
func BenchmarkDecoderStats(b *testing.B) {
	donnees := []byte(statsRealiste)
	b.ReportAllocs()
	for b.Loop() {
		var st conteneurStats
		if err := json.NewDecoder(bytes.NewReader(donnees)).Decode(&st); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDocker : relevé Docker complet (liste, inspect, stats) sur un
// faux proxy local, 10 conteneurs en marche. Mesure surtout le HTTP local.
func BenchmarkDocker(b *testing.B) {
	var liste strings.Builder
	liste.WriteString("[")
	for i := range 10 {
		if i > 0 {
			liste.WriteString(",")
		}
		liste.WriteString(`{"Id":"c` + string(rune('a'+i)) + `","Names":["/c` + string(rune('a'+i)) + `"],"State":"running","Labels":{"com.docker.compose.project":"site"}}`)
	}
	liste.WriteString("]")
	detail := `{"RestartCount":0,"HostConfig":{"RestartPolicy":{"Name":"unless-stopped"},"NetworkMode":"bridge"},
	  "State":{"OOMKilled":false,"StartedAt":"2026-11-10T08:15:30Z"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/containers/json":
			_, _ = w.Write([]byte(liste.String()))
		case strings.HasSuffix(r.URL.Path, "/stats"):
			_, _ = w.Write([]byte(statsRealiste))
		default:
			_, _ = w.Write([]byte(detail))
		}
	}))
	defer srv.Close()
	d, err := NewDocker(srv.URL)
	if err != nil {
		b.Fatal(err)
	}
	lot := metrics.NewBatch(256, nil)
	b.ReportAllocs()
	for b.Loop() {
		lot.Reset(0)
		if err := d.Collecter(lot); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(lot.Len()), "points/op")
}

// BenchmarkPlaceDocker : lecture d'une heure (SPEC § 496), 300 images et
// 100 volumes dont aucun ne sert.
func BenchmarkPlaceDocker(b *testing.B) {
	images := strings.TrimSuffix(strings.Repeat(`{"Id":"`+idB+`","RepoTags":["registre.example.org/equipe/application:1.2.3"],"RepoDigests":["x@`+idB+`"],"Size":900000000,"SharedSize":2000000,"Containers":0,"Created":1767225600,"Labels":{"a":"b","c":"d"}},`, 300), ",")
	volumes := strings.TrimSuffix(strings.Repeat(`{"Name":"donnees","Driver":"local","CreatedAt":"2026-01-02T03:04:05Z","Mountpoint":"/var/lib/docker/volumes/donnees/_data","Labels":{},"Options":null,"Scope":"local"},`, 100), ",")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/volumes") {
			_, _ = w.Write([]byte(`{"Volumes":[` + volumes + `]}`))
			return
		}
		_, _ = w.Write([]byte(`{"Images":[` + images + `],"BuildCache":[]}`))
	}))
	defer srv.Close()
	d, err := NewDocker(srv.URL)
	if err != nil {
		b.Fatal(err)
	}
	d.versionAPI = "1.51"
	b.ReportAllocs()
	for b.Loop() {
		d.place.lu = time.Time{}
		d.ajouterPlace(metrics.NewBatch(100, nil), nil, time.Now())
	}
}
