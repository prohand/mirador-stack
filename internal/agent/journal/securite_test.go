// SPDX-License-Identifier: GPL-3.0-or-later

package journal

import (
	"strings"
	"testing"
)

func TestMessageSecurite(t *testing.T) {
	ev := func(donnees string) string {
		return `<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><EventID>1</EventID></System><EventData>` + donnees + `</EventData></Event>`
	}
	d := func(nom, v string) string { return `<Data Name='` + nom + `'>` + v + `</Data>` }
	for _, x := range []struct {
		id        uint16
		xml, veut string
	}{
		{4625, ev(d("TargetUserName", "Administrateur") + d("IpAddress", "203.0.113.7") + d("SubjectUserName", "-")), "evenement=echec compte=Administrateur adresse=203.0.113.7"},
		{4625, ev(d("TargetUserName", "") + d("IpAddress", "-")), "evenement=echec"},
		{4625, ev(d("TargetUserName", "a b\n&quot; adresse=1.2.3.4")), `evenement=echec compte="a b\n\" adresse=1.2.3.4"`},
		{4624, ev(d("TargetUserName", "bob") + d("LogonType", "10") + d("IpAddress", "192.0.2.4")), "evenement=bureau compte=bob adresse=192.0.2.4"},
		{4720, ev(d("TargetUserName", "bob") + d("SubjectUserName", "admin")), "evenement=compte_cree compte=bob par=admin"},
		{4720, ev(d("TargetUserName", "PC1$")), ""},
		{4732, ev(d("TargetUserName", "Administrateurs") + d("MemberName", "CN=Bob Martin,OU=x") + d("MemberSid", "S-1-5-21-1")), `evenement=groupe compte="Bob Martin" groupe=Administrateurs`},
		{4732, ev(d("TargetUserName", "Administrateurs") + d("MemberName", "-") + d("MemberSid", "S-1-5-21-1")), "evenement=groupe compte=S-1-5-21-1 groupe=Administrateurs"},
		{1102, `<Event><UserData><LogFileCleared xmlns='http://manifests.microsoft.com/win/2004/08/windows/eventlog'><SubjectUserName>bob</SubjectUserName></LogFileCleared></UserData></Event>`, "evenement=journal_efface par=bob"},
		{9999, ev(""), ""}, {4720, "<Event", ""},
	} {
		if m := messageSecurite(x.id, x.xml); m != x.veut {
			t.Errorf("%d : %q, attendu %q", x.id, m, x.veut)
		}
	}
	if m := messageSecurite(4625, ev(d("TargetUserName", strings.Repeat("é", 500)))); len(m) > 200 {
		t.Errorf("nom sans borne : %d octets", len(m))
	}
	if r := requeteSecurite(7, 1000); !strings.Contains(r, "EventID=4625") || strings.Count(r, "[") != strings.Count(r, "]") || strings.Count(r, "(") != strings.Count(r, ")") {
		t.Errorf("requête : %s", r)
	}
	if c := lireCurseurEvenements("System=1;Application=2;Security=3"); c.String() != "System=1;Application=2;Security=3" {
		t.Errorf("curseur : %s", c)
	}
}
