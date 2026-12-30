// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// FuzzDNS : réponse abîmée d'un serveur DNS (SPEC § 554).
func FuzzDNS(f *testing.F) {
	nom := dnsmessage.MustNewName("example.org.")
	id := [2]byte{1, 2}
	q := dnsmessage.Question{Name: nom, Type: typeCAA, Class: dnsmessage.ClassINET}
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: 0x0102, Response: true}, Questions: []dnsmessage.Question{q},
		Answers: []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: nom, Type: typeCAA, Class: dnsmessage.ClassINET},
			Body: &dnsmessage.UnknownResource{Type: typeCAA, Data: ligneCAA("issue", "letsencrypt.org")}}}}
	b, err := m.Pack()
	if err != nil {
		f.Fatal(err)
	}
	if l, _, err := lireReponse(b, id, nom, typeCAA); err != nil || len(l) != 1 {
		f.Fatalf("exemple refusé : %v %v", l, err)
	}
	f.Add(b)
	f.Add(b[:20])
	f.Fuzz(func(t *testing.T, b []byte) {
		if l, _, err := lireReponse(b, id, nom, typeCAA); err == nil {
			lireCAA(l)
		}
		_, _, _, _ = lireAlias(b, id, nom)
	})
}
