// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !freebsd

package journal

import (
	"strings"
	"testing"
)

// SPEC § 181 (revue du 10/12) : _UID et _COMM (fixés par journald) sont
// demandés à journalctl et lus ; un _COMM qui n'est pas en UTF-8 (tableau
// d'octets) ne rend pas la ligne illisible.
func TestChampsJournald(t *testing.T) {
	if a := strings.Join((&Lecteur{}).arguments(), " "); !strings.Contains(a, "_UID") || !strings.Contains(a, "_COMM") {
		t.Errorf("champs sûrs non demandés : %s", a)
	}
	var e Entree
	l := `{"__CURSOR":"s=a;i=1","__REALTIME_TIMESTAMP":"1762596000123456","MESSAGE":"Accepted publickey for bob","PRIORITY":"6","_SYSTEMD_UNIT":"ssh.service","SYSLOG_IDENTIFIER":"sshd","_TRANSPORT":"syslog","_UID":"0","_COMM":"sshd-session"}`
	if !analyser([]byte(l), &e) || e.UID != "0" || e.Comm != "sshd-session" || !e.Journald {
		t.Errorf("champs sûrs mal lus : %+v", e)
	}
	l = `{"__CURSOR":"s=a;i=2","__REALTIME_TIMESTAMP":"1762596000123456","MESSAGE":"x","SYSLOG_IDENTIFIER":"sshd","_TRANSPORT":"syslog","_UID":"1000","_COMM":[115,115,104,100,255]}`
	if !analyser([]byte(l), &e) || e.UID != "1000" || e.Comm != "sshd\xff" {
		t.Errorf("_COMM en octets : %+v", e)
	}
}
