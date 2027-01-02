// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

// Les adresses de Mirador lui-même ne se bloquent pas (SPEC § 625), et aucune
// page n'attend le DNS.
func TestMiradorJamaisBloque(t *testing.T) {
	b := nouveauBanc(t)
	ctx, t0 := context.Background(), b.h.maintenant()
	panne, questions := false, 0
	avant := resoudreHote
	t.Cleanup(func() { resoudreHote = avant })
	resoudreHote = func(_ context.Context, h string) ([]netip.Addr, error) {
		questions++
		if panne || h != "mirador.exemple.fr" {
			return nil, errors.New("pas de réponse")
		}
		return []netip.Addr{netip.MustParseAddr("2001:db8:5::1"), netip.MustParseAddr("::ffff:203.0.113.80")}, nil
	}
	// Posés directement en base, comme un réglage déjà enregistré.
	if _, err := b.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('interface', '{"fuseau":"UTC","theme":"auto","menu":"gauche","ingestion":"https://mirador.exemple.fr:8443"}', 0, 'test')`); err != nil {
		t.Fatal(err)
	}
	r := blocageDefaut()
	regler := func() {
		t.Helper()
		if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", t0); err != nil {
			t.Fatal(err)
		}
	}
	regler()
	refus := func(x string) string {
		t.Helper()
		garde, err := b.c.jamaisBloquees(ctx, r, t0)
		if err != nil {
			t.Fatal(err)
		}
		q := &req{ip: netip.MustParseAddr("192.0.2.9"), t: t0}
		if strings.Contains(x, "/") {
			_, err = verifierPlage(q, garde, x)
		} else {
			_, err = verifierAjout(q, garde, x)
		}
		if err == nil {
			return ""
		}
		return err.Error()
	}
	// Liste éteinte : aucune question au DNS.
	b.c.tourAdressesMirador(ctx, t0)
	if questions != 0 {
		t.Errorf("%d questions au DNS, liste éteinte", questions)
	}
	r.Actif = true
	r.Ajouts = []AjoutBlocage{{IP: "203.0.113.80", Jusqu: t0.Add(time.Hour).Unix(), Par: "test"}, {IP: "203.0.113.81", Jusqu: t0.Add(time.Hour).Unix(), Par: "test"}}
	r.Plages = []AjoutBlocage{{IP: "2001:db8:5::/64", Jusqu: t0.Add(time.Hour).Unix(), Par: "test"}}
	regler()
	// Pas encore cherché, ou DNS en panne : comme avant.
	panne = true
	b.c.tourAdressesMirador(ctx, t0)
	if x := refus("203.0.113.80"); x != "" || questions != 1 {
		t.Errorf("DNS en panne : %q, %d questions", x, questions)
	}
	if l, err := b.c.listeBlocage(ctx, t0); err != nil || len(l.Publiees) != 2 || len(l.Plages) != 1 {
		t.Errorf("DNS en panne : %+v %v", l, err)
	}
	// Une minute après : trouvé, et déjà retiré de la liste publiée.
	panne = false
	b.c.tourAdressesMirador(ctx, t0.Add(time.Minute))
	if l, err := b.c.listeBlocage(ctx, t0.Add(time.Minute)); err != nil || !slices.Equal(l.Publiees, []string{"203.0.113.81"}) || len(l.Plages) != 0 || l.Ecartees != 2 {
		t.Errorf("liste publiée : %+v %v", l, err)
	}
	for _, x := range []string{"203.0.113.80", "2001:db8:5::1", "203.0.113.0/24", "2001:db8:5::/64"} {
		if e := refus(x); !strings.Contains(e, "dresse de Mirador") {
			t.Errorf("%s : %q", x, e)
		}
	}
	for _, x := range []string{"203.0.113.81", "198.51.100.0/24"} {
		if e := refus(x); e != "" {
			t.Errorf("%s refusée : %s", x, e)
		}
	}
	// Gardé 10 min ; une panne ensuite ne fait pas oublier l'adresse.
	n := questions
	b.c.tourAdressesMirador(ctx, t0.Add(2*time.Minute))
	panne = true
	b.c.tourAdressesMirador(ctx, t0.Add(12*time.Minute))
	if e := refus("203.0.113.80"); questions != n+1 || e == "" {
		t.Errorf("%d questions de plus, refus %q", questions-n, e)
	}
}

func TestHoteSeul(t *testing.T) {
	for a, veut := range map[string]string{"": "", "https://Mirador.exemple.fr": "mirador.exemple.fr", "https://mirador.exemple.fr:8443/x": "mirador.exemple.fr",
		"mirador.exemple.fr:443": "mirador.exemple.fr", "https://[2001:db8::1]:443": "2001:db8::1", "192.0.2.1": "192.0.2.1"} {
		if h := hoteSeul(a); h != veut {
			t.Errorf("%q : %q, %q attendu", a, h, veut)
		}
	}
}
