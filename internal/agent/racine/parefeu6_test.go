// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package racine

import (
	"errors"
	"testing"
)

var errFactice = errors.New("sortie illisible")

// Politique IPv6 (SPEC § 229) : ip6tables, sinon nftables en table
// « inet » ou « ip6 » (pas « ip ») ; nft lu une seule fois.
func TestPareFeuIPv6(t *testing.T) {
	const nftIPv4Seul = `table ip filter {
	chain input {
		type filter hook input priority filter; policy drop;
		tcp dport 22 accept
	}
}
`
	cas := []struct {
		nom       string
		prog      *progFactices
		outil     string
		politique string
		inconnu   bool
	}{
		{"ip6tables DROP", &progFactices{ipt: []byte(iptablesDrop), ipt6: []byte(iptablesDrop)}, "ip6tables", "DROP", false},
		{"IPv4 bloquée, ip6tables oublié", &progFactices{ipt: []byte(iptablesDrop), ipt6: []byte(iptablesAccept), errNft: errAbsent}, "ip6tables", "ACCEPT", false},
		{"nftables inet", &progFactices{ipt: []byte(iptablesAccept), ipt6: []byte(iptablesAccept), nft: []byte(nftDrop)}, "nftables", "DROP", false},
		{"nftables ip seulement", &progFactices{errIpt: errAbsent, errIpt6: errAbsent, nft: []byte(nftIPv4Seul)}, "aucun", "AUCUNE", false},
		{"aucun outil", &progFactices{errIpt: errAbsent, errIpt6: errAbsent, errNft: errAbsent}, "aucun", "AUCUNE", false},
		{"ip6tables illisible", &progFactices{ipt: []byte(iptablesDrop), errIpt6: errFactice, errNft: errAbsent}, "", "", true},
	}
	for _, c := range cas {
		t.Run(c.nom, func(t *testing.T) {
			pf, err := lirePareFeu(c.prog)
			if err != nil {
				t.Fatal(err)
			}
			if c.prog.appelsNft > 1 {
				t.Errorf("nft lu %d fois", c.prog.appelsNft)
			}
			if c.inconnu {
				if pf.IPv6 != nil {
					t.Errorf("inconnu attendu : %+v", pf.IPv6)
				}
				return
			}
			if pf.IPv6 == nil || pf.IPv6.Outil != c.outil || pf.IPv6.Politique != c.politique {
				t.Errorf("obtenu %+v", pf.IPv6)
			}
		})
	}
}
