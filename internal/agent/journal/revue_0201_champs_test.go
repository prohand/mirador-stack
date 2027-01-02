// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !freebsd

package journal

import "testing"

// journald permet un champ donné plusieurs fois, ou fait d'octets non UTF-8 :
// journalctl l'écrit alors en tableau. La ligne était perdue (ou vide).
func TestChampsRepetesOuEnOctets(t *testing.T) {
	const debut = `{"__CURSOR":"c1","__REALTIME_TIMESTAMP":"1762596000123456",`
	for _, c := range []struct {
		nom, suite, message, ident, unite string
		priorite                          int
	}{
		{"priorité répétée", `"MESSAGE":"erreur grave","PRIORITY":["3","4"],"SYSLOG_IDENTIFIER":"app","_SYSTEMD_UNIT":"a.service"}`, "erreur grave", "app", "a.service", 3},
		{"programme répété", `"MESSAGE":"erreur grave","PRIORITY":"3","SYSLOG_IDENTIFIER":["app","app2"]}`, "erreur grave", "app", "", 3},
		{"programme en octets", `"MESSAGE":"erreur grave","PRIORITY":"3","SYSLOG_IDENTIFIER":[97,112,112]}`, "erreur grave", "app", "", 3},
		{"message répété", `"MESSAGE":["erreur grave","suite"],"PRIORITY":"3","SYSLOG_IDENTIFIER":"app"}`, "erreur grave\nsuite", "app", "", 3},
		{"message répété, en octets", `"MESSAGE":[[97,98],"c",null],"PRIORITY":"3","SYSLOG_IDENTIFIER":"app"}`, "ab\nc", "app", "", 3},
		{"priorité absurde", `"MESSAGE":"x","PRIORITY":{"a":1},"SYSLOG_IDENTIFIER":"app"}`, "x", "app", "", 6},
		{"tableaux emboîtés", `"MESSAGE":[[["x"]]],"PRIORITY":"3","SYSLOG_IDENTIFIER":"app"}`, "", "app", "", 3},
	} {
		var e Entree
		if !analyser([]byte(debut+c.suite), &e) {
			t.Errorf("%s : ligne perdue", c.nom)
			continue
		}
		if e.Message != c.message || e.Ident != c.ident || e.Unite != c.unite || e.Priorite != c.priorite || e.Curseur != "c1" {
			t.Errorf("%s : %+v", c.nom, e)
		}
	}
}
