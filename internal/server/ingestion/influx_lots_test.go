// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/stockage"
)

// corpsRepete : n lignes de 200 champs, avec 1,8 Kio de tags chacune.
func corpsRepete(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "m,l=%d,t=%s,u=%s ", i, strings.Repeat("v", 900), strings.Repeat("w", 900))
		for j := range 200 {
			if j > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "c%d=1", j)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Lots bornés en octets (SPEC § 309) : rien n'est perdu ni donné deux fois.
func TestInfluxLots(t *testing.T) {
	lim, maintenant := LimitesDecodageDefaut(), time.Now()
	c, err := lireInflux(strings.NewReader(corpsRepete(50)), false, "", lim, maintenant)
	if err != nil || c.points != 10_000 {
		t.Fatalf("%v, %d points", err, c.points)
	}
	lots, vues := 0, map[string]bool{}
	err = c.lots(func(l []stockage.Serie) error {
		lots++
		octets := 0
		for _, s := range l {
			octets += octetsEtiquettes(&s)
			k := s.Valeur("__name__") + "|" + s.Valeur("l")
			if vues[k] || len(s.Points) != 1 {
				t.Fatalf("%s : donnée deux fois ou %d points", k, len(s.Points))
			}
			vues[k] = true
		}
		if octets > maxOctetsLot {
			t.Errorf("lot de %d octets", octets)
		}
		return nil
	})
	if err != nil || len(vues) != 10_000 || lots < 4 {
		t.Errorf("%v : %d séries en %d lots", err, len(vues), lots)
	}
	// Requête ordinaire : un seul lot.
	c, _ = lireInflux(strings.NewReader(strings.Repeat("cpu,host=a,cpu=1 user=1,system=2,idle=3\n", 1000)), false, "", lim, maintenant)
	lots = 0
	if _ = c.lots(func([]stockage.Serie) error { lots++; return nil }); lots != 1 {
		t.Errorf("%d lots", lots)
	}
	// Écriture en échec : on s'arrête au premier lot.
	c, _ = lireInflux(strings.NewReader(corpsRepete(50)), false, "", lim, maintenant)
	lots = 0
	if err := c.lots(func([]stockage.Serie) error { lots++; return errStockage }); !errors.Is(err, errStockage) || lots != 1 {
		t.Errorf("%v après %d lots", err, lots)
	}
	// Trop de points : refusé avant d'avoir rien donné.
	lim.MaxPoints = 9_999
	if _, err := lireInflux(strings.NewReader(corpsRepete(50)), false, "", lim, maintenant); !errors.Is(err, ErrTropGros) {
		t.Errorf("trop de points : %v", err)
	}
}

// Par l'entrée HTTP : une seule réponse, compteurs de toute la requête.
func TestEntreeInfluxLots(t *testing.T) {
	b := nouveauBanc(t, nil)
	if c := b.envoyer(protocole.CheminInflux+"/api/v2/write", tokenPC, "", []byte(corpsRepete(50))).Code; c != http.StatusNoContent {
		t.Fatalf("code %d", c)
	}
	n := 0
	b.mem.Lire(func(series []stockage.Serie, _ []stockage.Ligne) { n = len(series) })
	refusees := int(b.g.Compteurs.SeriesRefusees.Load())
	if n == 0 || n+refusees != 10_000 || int(b.g.Compteurs.Points.Load()) != n {
		t.Errorf("%d écrites, %d refusées, %d points", n, refusees, b.g.Compteurs.Points.Load())
	}
}

func BenchmarkInflux(b *testing.B) {
	lim, maintenant := LimitesDecodageDefaut(), time.Now()
	var s strings.Builder
	for i := range 300 {
		fmt.Fprintf(&s, "net,host=opnsense,interface=vlan%d bytes_recv=%di,bytes_sent=12i,err_in=0i 1700000000000000000\n", i, i)
	}
	corps := s.String()
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := DecoderInflux(strings.NewReader(corps), false, "", lim, maintenant); err != nil {
			b.Fatal(err)
		}
	}
}
