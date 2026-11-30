// SPDX-License-Identifier: GPL-3.0-or-later

package installcollecteur

import (
	"regexp"
	"strconv"
	"testing"

	"mirador-stack/internal/agent/config"
)

// Écoutes permises par le service systemd (SPEC § 146) : le seul port UDP
// ouvert est celui du NetFlow, le même que celui imposé par la
// configuration ; tout le reste de l'UDP (sauf le port 0 du SNMP) et les
// ports TCP privilégiés restent refusés.
func TestEcoutesDuService(t *testing.T) {
	s := string(Script)
	permis := regexp.MustCompile(`(?m)^SocketBindAllow=(.*)$`).FindAllStringSubmatch(s, -1)
	if len(permis) != 1 || permis[0][1] != "udp:"+strconv.Itoa(config.PortNetFlow) {
		t.Fatalf("SocketBindAllow : %v (udp:%d seul attendu)", permis, config.PortNetFlow)
	}
	for _, regle := range []string{"SocketBindDeny=udp:1-65535", "SocketBindDeny=tcp:1-1023"} {
		if !regexp.MustCompile(`(?m)^` + regle + `$`).MatchString(s) {
			t.Errorf("%s absent", regle)
		}
	}
	// « any » casserait le SNMP (bind explicite sur le port 0).
	if regexp.MustCompile(`(?m)^SocketBindDeny=any`).MatchString(s) {
		t.Error("SocketBindDeny=any : le SNMP serait cassé")
	}
}
