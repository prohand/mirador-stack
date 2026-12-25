// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

func TestComptesAdmin(t *testing.T) {
	r := t.TempDir()
	poserFichier(t, r, "etc/passwd", `root:x:0:0::/root:/bin/bash
double:x:0:0::/root:/bin/bash
alice:x:1000:1000::/home/alice:/bin/bash
bob:x:1001:27::/home/bob:/bin/bash
debian:x:1002:1002::/home/debian:/bin/sh
sauvegarde:x:1003:1003::/home/s:/usr/sbin/nologin
simple:x:1004:1004::/home/simple:/bin/bash
robot:x:1005:1005::/home/robot:/bin/bash
mal:formee
`)
	poserFichier(t, r, "etc/group", "root:x:0:\nsudo:x:27:alice,sauvegarde\ndocker:x:998:debian\nautre:x:1:simple\n")
	lire := func() string {
		var l []string
		for _, x := range comptesAdmin(r, []SudoSansMdp{{Qui: "robot", Commandes: 1}, {Qui: "%autres"}}) {
			l = append(l, fmt.Sprintf("%s=%d", x.Nom, x.Derniere))
		}
		return strings.Join(l, " ")
	}
	if got, v := lire(), "double=-1 alice=-1 bob=-1 debian=-1 robot=-1"; got != v {
		t.Errorf("sans lastlog : %q, attendu %q", got, v)
	}
	b := make([]byte, 1003*tailleLastlog)
	binary.NativeEndian.PutUint32(b[1000*tailleLastlog:], 1_790_000_000)
	binary.NativeEndian.PutUint32(b[1002*tailleLastlog:], 0xFFFFFFF0)
	poserFichier(t, r, "var/log/lastlog", string(b))
	if got, v := lire(), "double=0 alice=1790000000 bob=0 debian=-1 robot=0"; got != v {
		t.Errorf("avec lastlog : %q, attendu %q", got, v)
	}
}
