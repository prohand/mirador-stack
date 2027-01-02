// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package racine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// nft est là mais ne se lit pas : politique inconnue, jamais « ACCEPT » (SPEC § 625).
func TestPareFeuNftIllisible(t *testing.T) {
	trop := fmt.Errorf("/usr/sbin/nft : %w", errSortieTropLongue)
	pf, err := lirePareFeu(&progFactices{ipt: []byte(iptablesAccept), ipt6: []byte(iptablesAccept), errNft: trop})
	if err == nil || pf != nil || !strings.Contains(err.Error(), "nft") {
		t.Errorf("iptables ouvert, nft illisible : %+v %v", pf, err)
	}
	if pf, err = lirePareFeu(&progFactices{errIpt: errAbsent, errNft: trop}); err == nil || pf != nil || !strings.Contains(err.Error(), "nft") {
		t.Errorf("nft seul, illisible : %+v %v", pf, err)
	}
	// iptables bloque déjà : connu, même si nft ne se lit pas. IPv6 : inconnu.
	pf, err = lirePareFeu(&progFactices{ipt: []byte(iptablesDrop), ipt6: []byte(iptablesAccept), errNft: trop})
	if err != nil || pf.Politique != "DROP" || pf.IPv6 != nil {
		t.Errorf("iptables fermé : %+v %v", pf, err)
	}
	// Pas de nft du tout : iptables dit vrai.
	pf, err = lirePareFeu(&progFactices{ipt: []byte(iptablesAccept), errNft: errAbsent})
	if err != nil || pf.Politique != "ACCEPT" {
		t.Errorf("sans nft : %+v %v", pf, err)
	}
}

// « nft -t » d'abord ; la sortie entière seulement si « -t » n'est pas connu.
func TestLireNft(t *testing.T) {
	for _, x := range []struct {
		nom    string
		err    error
		appels string
	}{
		{"connu", nil, "-t list ruleset"},
		{"vieux nft", errors.New("exit status 1"), "-t list ruleset|list ruleset"},
		{"absent", errAbsent, "-t list ruleset"},
		{"trop long", fmt.Errorf("nft : %w", errSortieTropLongue), "-t list ruleset"},
		{"trop lent", fmt.Errorf("nft : %w", context.DeadlineExceeded), "-t list ruleset"},
	} {
		var appels []string
		_, err := lireNft(func(args ...string) ([]byte, error) {
			appels = append(appels, strings.Join(args, " "))
			if args[0] == "-t" {
				return nil, x.err
			}
			return []byte("table inet x {\n}\n"), nil
		})
		if a := strings.Join(appels, "|"); a != x.appels || x.nom == "vieux nft" && err != nil {
			t.Errorf("%s : %s, %v", x.nom, a, err)
		}
	}
}

// Un programme arrêté en route : son début de réponse n'est pas une réponse.
func TestLancerArreteEnRoute(t *testing.T) {
	const sh = "/usr/bin/env"
	if verifierProgramme(sh) != nil {
		t.Skip(sh + " absent ou n'appartenant pas à root")
	}
	b, err := programmesSysteme{delai: 300 * time.Millisecond}.lancer(sh, "sh", "-c", "echo 'table inet x {'; exec sleep 5")
	if !errors.Is(err, context.DeadlineExceeded) || len(b) != 0 {
		t.Errorf("%q, %v", b, err)
	}
}

// Une règle plus longue que 64 Kio ne cache pas la suite.
func TestNftLigneLongue(t *testing.T) {
	regle := "\t\ttcp dport { " + strings.Repeat("20000-20010, ", 8000) + "1 } accept\n"
	rs := strings.Replace(nftDrop, "\tchain input {\n", "\tchain autre {\n"+regle+"\t}\n\tchain input {\n", 1)
	if n, pol := analyserNft([]byte(rs), "ip"); pol != "DROP" || n != 3 {
		t.Errorf("%d règles, %q", n, pol)
	}
}
