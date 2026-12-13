// SPDX-License-Identifier: GPL-3.0-or-later

package unifi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// Retour du 13/12 : une passerelle OPNsense branchée en LAG (ports 12 et
// 13) n'est pas un client du contrôleur ; seule la table des MAC de ses
// ports la montre. Port de liaison (plus de 8 adresses) : seulement le
// nombre. Port sans table mais avec « last_connection » : cette adresse.
func TestPortsMacsEtLAG(t *testing.T) {
	var gros []string
	for i := 0; i < 40; i++ {
		gros = append(gros, fmt.Sprintf(`{"mac":"02:00:00:00:00:%02x","vlan":1}`, i))
	}
	js := `{"data":[{"name":"USW-24-G2","mac":"d8:b3:70:3e:3e:53","type":"usw","state":1,"port_table":[
{"port_idx":12,"name":"LAGG Firewall","speed":1000,"aggregated_by":false,"mac_table":[{"mac":"7c:5a:1c:82:97:ee","vlan":35,"age":0}]},
{"port_idx":13,"name":"Port 13","speed":1000,"aggregated_by":12,"mac_table":[{"mac":"7c:5a:1c:82:97:ee","vlan":30}]},
{"port_idx":24,"name":"Liaison","speed":1000,"aggregated_by":false,"mac_table":[` + strings.Join(gros, ",") + `]},
{"port_idx":3,"name":"Port 3","speed":100,"mac_table":null,"last_connection":{"mac":"f4:e2:c6:f7:af:dd","ip":"192.168.35.252"}}]}]}`
	var r struct {
		Data []Appareil `json:"data"`
	}
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		t.Fatal(err)
	}
	if m := r.Data[0].Ports[2].Macs; m.Total != 40 || len(m.Macs) != maxMacsPort {
		t.Errorf("port de liaison : %d gardées sur %d", len(m.Macs), m.Total)
	}
	b := metrics.NewBatch(1000, nil)
	Ajouter(b, "default", Donnees{Appareils: r.Data})
	pts := points(b)
	base := "|name=USW-24-G2|site_name=default|port_num="
	for k, v := range map[string]float64{
		"mirador_unifi_port_mac_info" + base + "12|mac=7c:5a:1c:82:97:ee": 1,
		"mirador_unifi_port_mac_info" + base + "13|mac=7c:5a:1c:82:97:ee": 1,
		"mirador_unifi_port_lag_info" + base + "13|lag=12":                1,
		"mirador_unifi_port_macs" + base + "24":                           40,
		"mirador_unifi_port_mac_info" + base + "3|mac=f4:e2:c6:f7:af:dd":  1,
	} {
		if pts[k] != v {
			t.Errorf("%s = %v, attendu %v", k, pts[k], v)
		}
	}
	for k := range pts {
		if strings.HasPrefix(k, "mirador_unifi_port_mac_info"+base+"24|") {
			t.Error("adresses d'un port de liaison envoyées")
		}
		if strings.HasPrefix(k, "mirador_unifi_port_lag_info"+base+"12|") || strings.HasPrefix(k, "mirador_unifi_port_lag_info"+base+"24|") {
			t.Errorf("LAG inventé : %s", k)
		}
	}
}
