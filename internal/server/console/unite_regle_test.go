// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "testing"

// Une part (octets sur octets) n'est pas une taille : « 0,9 o » sur la fiche
// de « Redis presque plein ».
func TestUniteDeRegle(t *testing.T) {
	for expr, voulu := range map[string]string{
		`100 * avg by (instance) (rate(node_cpu_seconds_total{mode="steal"}[5m])) > 10`:      "percent",
		`100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m]))) > 90`: "percent",
		`rate(node_disk_read_time_seconds_total[5m]) > 0.2`:                                  "s",
		`max by (instance) (redis_memory_used_bytes) / (max by (instance) (redis_memory_max_bytes) > 0) > 0.9 and on (instance) redis_instance_info{maxmemory_policy="noeviction"}`: "percentunit",
		`(1 - node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes) > 0.9`:                                                                                                   "percentunit",
		`(1 - node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes) * 100 > 90`:                                                                                              "percent",
		`node_filesystem_avail_bytes < 1e9`:                      "bytes",
		`node_hwmon_temp_celsius > 80`:                           "celsius",
		`probe_duration_seconds > 5`:                             "s",
		`node_load5 > 4`:                                         "",
		`rate(node_network_receive_bytes_total[5m]) / 1e6 > 100`: "bytes",
	} {
		if u := uniteDeRegle(expr); u != voulu {
			t.Errorf("%s : %q, attendu %q", expr, u, voulu)
		}
	}
}
