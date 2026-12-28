// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"strings"
	"testing"
	"time"
)

// Lignes proposées, à partir de ce que le DNS dit vraiment.
func TestProposer(t *testing.T) {
	const d = "example.org"
	cle := Cle{"dkim", "MIIB " + strings.Repeat("A", 200)}
	for nom, x := range map[string]struct {
		dns    map[string][]string
		cle    Cle
		domine string
		voulu  string // SPF, DKIM, DMARC
	}{
		"rien, reçoit des mails": {map[string][]string{"mx:" + d: {"m.example.org."}}, Cle{}, d, "v=spf1 mx ~all||v=DMARC1; p=none; rua=mailto:postmaster@example.org"},
		"rien, pas de mail":      {map[string][]string{}, Cle{}, d, "v=spf1 -all||v=DMARC1; p=reject"},
		"n'envoie que":           {map[string][]string{}, cle, d, "|v=DKIM1; k=rsa; p=MIIB" + strings.Repeat("A", 200) + "|v=DMARC1; p=none; rua=mailto:postmaster@example.org"},
		"clé courte":             {map[string][]string{"mx:" + d: {"m.example.org."}, "txt:" + d: {"v=spf1 mx -all"}, "txt:_dmarc." + d: {"v=DMARC1; p=reject"}}, Cle{"ed", "AAAA"}, d, "|v=DKIM1; k=ed25519; p=AAAA|"},
		"tout Internet":          {map[string][]string{"mx:" + d: {"m.example.org."}, "txt:" + d: {"v=spf1 mx +all"}, "txt:_dmarc." + d: {"v=DMARC1;p=none; rua=mailto:a@example.org;"}}, Cle{}, d, "v=spf1 mx ~all||v=DMARC1; p=quarantine; rua=mailto:a@example.org"},
		"pas de fin":             {map[string][]string{"mx:" + d: {"m.example.org."}, "txt:" + d: {"v=spf1 a mx"}, "txt:_dmarc." + d: {"v=DMARC1; p=quarantine; pct=5"}}, Cle{}, d, "v=spf1 a mx ~all||"},
		"fin ailleurs":           {map[string][]string{"mx:" + d: {"m.example.org."}, "txt:" + d: {"v=spf1 redirect=x.example.net"}, "txt:x.example.net": {"v=spf1 ?all"}, "txt:_dmarc." + d: {"v=DMARC1; p=reject"}}, Cle{}, d, "||"},
		"écrit deux fois":        {map[string][]string{"mx:" + d: {"m.example.org."}, "txt:" + d: {"v=spf1 mx -all", "v=spf1 a -all"}, "txt:_dmarc." + d: {"v=DMARC1; p=none", "v=DMARC1; p=reject"}}, Cle{}, d, "||"},
		"sous-domaine":           {map[string][]string{"mx:mail." + d: {"m.example.org."}, "txt:mail." + d: {"v=spf1 mx -all"}, "txt:_dmarc." + d: {"v=DMARC1; p=none"}}, Cle{}, "mail." + d, "||"},
	} {
		r := (&Suivi{DNS: &fauxDNS{noms: x.dns}}).domaine(t.Context(), x.domine, x.cle, Domaine{}, time.Unix(1_800_000_000, 0))
		var l []string
		for _, q := range []string{"SPF", "DKIM", "DMARC"} {
			p, ok := r.Proposer(x.domine, q, x.cle)
			if !ok {
				p.Valeur = ""
			} else if p.Note == "" || p.Type != "TXT" || !strings.HasSuffix(p.Nom, x.domine) {
				t.Errorf("%s : %+v", nom, p)
			}
			l = append(l, p.Valeur)
		}
		if y := strings.Join(l, "|"); y != x.voulu {
			t.Errorf("%s : %s\nvoulu %s", nom, y, x.voulu)
		}
	}
	long := Domaine{Recoit: true, SPF: Point{Etat: Attention, Texte: spfIncomplet, Detail: "v=spf1 " + strings.Repeat("a ", 200) + "…"}}
	if _, ok := long.Proposer(d, "SPF", Cle{}); ok {
		t.Error("ligne coupée : rien à proposer")
	}
}
