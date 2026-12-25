// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
numero:x:1006:1006::/home/n:/bin/bash
fini:x:1007:27::/home/f:/bin/bash
verrou:x:1008:27::/home/v:/bin/bash
mal:formee
`)
	poserFichier(t, r, "etc/shadow", "alice:*:19000:0:99999:7:::\nfini:!:19000:0:99999:7::1:\nverrou:!:19000:0:99999:7::99999:\n")
	poserFichier(t, r, "etc/group", "root:x:0:\nsudo:x:27:alice,sauvegarde\ndocker:x:998:debian\nautre:x:1:simple\n")
	lire := func() string {
		var l []string
		for _, x := range comptesAdmin(r, []SudoSansMdp{{Qui: "robot", Commandes: 1}, {Qui: "%autres"}, {Qui: "#1006"}}) {
			l = append(l, fmt.Sprintf("%s=%d", x.Nom, x.Derniere))
		}
		return strings.Join(l, " ")
	}
	if got, v := lire(), "double=-1 alice=-1 bob=-1 debian=-1 robot=-1 numero=-1 verrou=-1"; got != v {
		t.Errorf("sans lastlog : %q, attendu %q", got, v)
	}
	b := make([]byte, 1003*tailleLastlog)
	binary.NativeEndian.PutUint32(b[1000*tailleLastlog:], 1_790_000_000)
	binary.NativeEndian.PutUint32(b[1002*tailleLastlog:], 0xFFFFFFF0)
	poserFichier(t, r, "var/log/lastlog", string(b))
	if got, v := lire(), "double=0 alice=1790000000 bob=0 debian=-1 robot=0 numero=0 verrou=0"; got != v {
		t.Errorf("avec lastlog : %q, attendu %q", got, v)
	}
	// Plus écrit depuis longtemps : il ne dit plus rien.
	vieux := time.Now().Add(-100 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(r, "var/log/lastlog"), vieux, vieux); err != nil {
		t.Fatal(err)
	}
	if got := lire(); !strings.HasPrefix(got, "double=-1 alice=-1 ") {
		t.Errorf("lastlog figé : %q", got)
	}
}
