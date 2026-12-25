// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestRisquesConteneur(t *testing.T) {
	for _, x := range []struct{ liste, detail, attendu string }{
		{`{}`, `{}`, `[]`},
		{`{}`, `{"HostConfig":{"Privileged":true,"CapAdd":["CAP_SYS_ADMIN","NET_ADMIN","sys_module"]}}`, `[[privilegie ] [capacites SYS_ADMIN, SYS_MODULE]]`},
		{`{}`, `{"Mounts":[{"Source":"/var/run/docker.sock","RW":false}]}`, `[[socket ]]`},
		// Lu seulement (sondes) ou dossier ordinaire : rien.
		{`{}`, `{"Mounts":[{"Source":"/","RW":false},{"Source":"/srv/data","RW":true},{"Source":"","RW":true}]}`, `[]`},
		{`{}`, `{"Mounts":[{"Source":"/etc/","RW":true},{"Source":"/","RW":true}]}`, `[[hote /, /etc]]`},
		// Boucle locale : pas ouvert à tous ; IPv4 et IPv6 réunis.
		{`{"Ports":[{"IP":"0.0.0.0","PrivatePort":5432,"PublicPort":5433,"Type":"tcp"},{"IP":"::","PrivatePort":5432,"PublicPort":5433,"Type":"tcp"},{"IP":"127.0.0.1","PrivatePort":80,"PublicPort":8080,"Type":"tcp"},{"PrivatePort":81,"Type":"tcp"}]}`, `{}`, `[[port 5433:5432/tcp]]`},
	} {
		var c conteneurListe
		var d conteneurDetail
		if json.Unmarshal([]byte(x.liste), &c) != nil || json.Unmarshal([]byte(x.detail), &d) != nil {
			t.Fatal(x)
		}
		if s := fmt.Sprint(risquesConteneur(c, d)); s != x.attendu {
			t.Errorf("%s %s : %s, attendu %s", x.liste, x.detail, s, x.attendu)
		}
	}
	var c conteneurListe
	var ps []string
	for i := range 100 {
		ps = append(ps, fmt.Sprintf(`{"IP":"::","PrivatePort":%d,"PublicPort":%d,"Type":"tcp"}`, 20000+i, 30000+i))
	}
	_ = json.Unmarshal([]byte(`{"Ports":[`+strings.Join(ps, ",")+`]}`), &c)
	if r := risquesConteneur(c, conteneurDetail{}); len(r) != 1 || len(r[0][1]) > maxDetailRisque+5 || !strings.HasSuffix(r[0][1], "/tcp, …") {
		t.Errorf("détail trop long : %v", r)
	}
}
