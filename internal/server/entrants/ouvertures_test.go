// SPDX-License-Identifier: GPL-3.0-or-later

package entrants

import (
	"context"
	"testing"
	"time"
)

// Sans crédit d'ouverture (SPEC § 303) : nouvelle alerte refusée, mais une
// alerte ouverte peut toujours s'aggraver et se terminer.
func TestCreditOuvertures(t *testing.T) {
	ctx, db := context.Background(), baseTest(t)
	t0 := time.Unix(1_800_000_000, 0)
	id, _, err := Creer(ctx, db, Webhook{Nom: "j", Format: FormatJSON, Gravite: "warning", Actif: true}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	w := Webhook{ID: id, Gravite: "warning"}
	reste := 1
	un := func(m Message) string {
		t.Helper()
		e, _, err := Appliquer(ctx, db, w, []Message{m}, t0, func() bool { reste--; return reste >= 0 })
		if err != nil {
			t.Fatal(err)
		}
		return e[0]
	}
	gravite := func() (g string) {
		_ = db.QueryRow(`SELECT gravite FROM webhooks_entrants_alertes WHERE cle = 'a'`).Scan(&g)
		return g
	}
	a := Message{Cle: "a", Titre: "a", Source: "nas", Gravite: "warning"}
	if e := un(a); e != EffetOuverte {
		t.Fatal(e)
	}
	if e := un(a); e != EffetGardee || reste != 0 {
		t.Errorf("répétée : %q, reste %d (gratuit attendu)", e, reste)
	}
	if e := un(Message{Cle: "b", Titre: "b", Source: "nas"}); e != EffetSouvent {
		t.Errorf("nouvelle sans crédit : %q", e)
	}
	a.Gravite = "critical"
	if e := un(a); e != EffetGardee || gravite() != "critical" {
		t.Errorf("aggravation perdue : %q, %s", e, gravite())
	}
	a.Gravite = "info"
	if un(a); gravite() != "critical" {
		t.Errorf("baisse sans crédit : %s", gravite())
	}
	reste = 1
	if un(a); gravite() != "info" {
		t.Errorf("baisse avec crédit : %s", gravite())
	}
	if e := un(Message{Cle: "a", Fin: true}); e != EffetFermee {
		t.Errorf("fin : %q", e)
	}
	if e := un(a); e != EffetSouvent {
		t.Errorf("rouverte sans crédit : %q", e)
	}
}
