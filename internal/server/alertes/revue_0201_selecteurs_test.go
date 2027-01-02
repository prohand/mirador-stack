// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import "testing"

// Sélecteurs d'un silence ou d'une maintenance après un renommage (revue du
// 02/01/2027) : seul le nom exact change, dans les étiquettes demandées.
func TestSelecteurSuitLeRenommage(t *testing.T) {
	for _, x := range []struct{ avant, apres string }{
		{`{alertname="AgentMuet",instance="pve.1"}`, `{alertname="AgentMuet", instance="hyper+1"}`},
		{`{instance=~"nas|pve\\.1|web"}`, `{instance=~"nas|hyper\\+1|web"}`},
		{`{alertname="X",host="pve.1",instance!="pve.1"}`, `{alertname="X", host="hyper+1", instance!="hyper+1"}`},
		{`{alertname="pve.1"}`, ""},           // pas le nom d'une machine
		{`{instance="pve.10"}`, ""},           // une autre machine
		{`{instance=~"pve.*"}`, ""},           // expression libre
		{`{alertname="X",sonde="pve.1"}`, ""}, // une sonde du même nom
		{`{alertname="X",commentaire="a`, ""}, // illisible : laissé
		{`machine:pve.1`, ""},                 // suivi ailleurs
	} {
		got, ok := RenommerDansSelecteur(x.avant, EtiquettesMachine, "pve.1", "hyper+1")
		if x.apres == "" {
			if ok || got != x.avant {
				t.Errorf("%s : changé en %s", x.avant, got)
			}
			continue
		}
		if !ok || got != x.apres {
			t.Errorf("%s : %s, attendu %s", x.avant, got, x.apres)
		}
	}
}
