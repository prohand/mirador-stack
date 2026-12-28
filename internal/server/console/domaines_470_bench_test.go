// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"testing"

	"mirador-stack/internal/server/dnspublic"
)

// Mesure (SPEC § 470) : 50 domaines de 40 noms, le plus gros cas permis.
func TestMesureDomaines(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	r := dnspublic.Resultats{Domaines: map[string]dnspublic.Domaine{}}
	var noms []string
	for i := range 50 {
		nom := fmt.Sprintf("example%d.org", i)
		noms = append(noms, nom)
		d := dnspublic.Domaine{SPF: dnspublic.Point{Etat: "attention", Texte: "x"}, Hotes: map[string]dnspublic.Hote{}}
		for j := range 40 {
			d.Hotes[fmt.Sprintf("s%d.%s", j, nom)] = dnspublic.Hote{Adresses: []string{"203.0.113.7", "2001:db8::7"}, Vu: 1_800_000_000, Reseaux: map[string]int64{"203.0.113.0/24": 1, "2001:db8::/48": 1}}
		}
		r.Domaines[nom] = d
	}
	brut, _ := json.Marshal(r)
	l, _ := json.Marshal(noms)
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', ?, 0, 't'), ('dns_public.resultats', ?, 0, 't')`, string(l), string(brut))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, u := range []string{cheminDomaines, "/domains/example1.org"} {
		x := testing.Benchmark(func(p *testing.B) {
			p.ReportAllocs()
			for range p.N {
				if code, _, _ := b.get(c, u); code != 200 {
					p.Fatal(code)
				}
			}
		})
		t.Logf("%s : %.1f ms, %d Ko alloués ; %d Ko en base", u, float64(x.NsPerOp())/1e6, x.AllocedBytesPerOp()/1024, len(brut)/1024)
		if x.NsPerOp() > 1e9 {
			t.Errorf("%s : plus d'une seconde", u)
		}
	}
}
