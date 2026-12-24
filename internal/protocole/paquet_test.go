// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"strings"
	"testing"
)

func TestLignePaquet(t *testing.T) {
	const fin = "IN=eth0 OUT= MAC=52:54:00:12:34:56:aa:bb:cc:dd:ee:ff:08:00 SRC=45.0.0.2 DST=192.0.2.1 LEN=60 TOS=0x00 PREC=0x00 TTL=50 ID=54321 DF PROTO=TCP SPT=44321 DPT=22 WINDOW=64240 RES=0x00 SYN URGP=0"
	oui := []string{
		"[12345.678901] [UFW BLOCK] " + fin,
		"DROP_IN: " + fin,
		"DROP" + fin, // préfixe collé
		"CHAIN=INPUT DROP/IN: " + fin,
		"input drop: " + fin, "INPUT: " + fin, "audit drop: " + fin,
		"[WAN_LOCAL-default-D]" + fin,
		strings.Repeat("p", 127) + fin,
		fin + " OPT (020405B40402080A) MARK=0x1 ",
		fin + " OPT (TRUNCATED)",
		"x IN= OUT=eth0 SRC=10.0.0.5 DST=8.8.4.4 LEN=60 TC=0 HOPLIMIT=64 FLOWLBL=0 FRAG:64 PROTO=UDP SPT=1 DPT=53 LEN=40 UID=0 GID=0",
		"x IN=eth0 OUT= SRC=45.0.0.2 DST=192.0.2.1 LEN=88 PROTO=ICMP TYPE=3 CODE=1 [SRC=192.0.2.1 DST=45.0.0.2 LEN=60 PROTO=TCP INCOMPLETE [8 bytes] ]",
		"x IN=eth0 OUT= *** SRC=*** DST=*** PROTO=TCP DPT=22", // masqué par l'agent
	}
	for _, l := range oui {
		if !LignePaquet(l) {
			t.Errorf("refusée : %s", l)
		}
	}
	non := []string{
		"Invalid user " + fin + " from 45.0.0.2 port 4000",
		`audit: type=1100 audit(1.2:3): pid=1 uid=0 msg='op=PAM acct="` + fin,
		`GET /?` + fin + ` HTTP/1.1" 404`,
		"lockd: cannot monitor " + fin,
		"cgroup: fork rejected by pids controller in /user.slice/x " + fin,
		"IN= OUT= SRC=1 [1234]: segfault at 0 ip 0 sp 0 error 4",
		strings.Repeat("p", 128) + fin,
		"IN=eth0 OUT= LEN=60 PROTO=TCP", // pas de source
		"OUT= IN=eth0 SRC=45.0.0.2",
	}
	for _, l := range non {
		if LignePaquet(l) {
			t.Errorf("acceptée : %s", l)
		}
	}
	if !LignePaquetSeule(fin) || LignePaquetSeule("x "+fin) {
		t.Error("LignePaquetSeule")
	}
}

func TestOriginePareFeu(t *testing.T) {
	for _, c := range []struct {
		ident, unite, conteneur string
		declare, ok             bool
	}{
		{"kernel", "", "", false, true},
		{"kernel", "session-3.scope", "", false, false}, // logger -t kernel
		{"kernel", "", "web", false, false},
		{"ulogd", "ulogd2.service", "", false, true},
		{"ulogd", "session-3.scope", "", false, false},
		{"", "", "", false, false},
		{"", "", "", true, true}, // équipement sans nom de programme
		{"sshd", "ssh.service", "", false, false},
		{"dropbear", "", "", true, false},
	} {
		if OriginePareFeu(c.ident, c.unite, c.conteneur, c.declare) != c.ok {
			t.Errorf("%+v", c)
		}
	}
}
