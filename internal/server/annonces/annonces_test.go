// SPDX-License-Identifier: GPL-3.0-or-later

package annonces

import (
	"sync"
	"testing"
)

func TestAnnonces(t *testing.T) {
	c := Nouveau()
	c.Dire(Tout, "") // sans page ouverte : rien
	admin := c.Abonner(nil)
	limite := c.Abonner(func(m string) bool { return m == "nas" })
	c.Dire(Alertes, "web")
	c.Dire(Sondes, "")
	if s := c.Prendre(admin).String(); s != "alertes sondes" {
		t.Errorf("compte complet : %q", s)
	}
	if s := c.Prendre(limite); s != 0 || len(limite.C) != 0 {
		t.Errorf("compte limité prévenu d'une autre machine : %q", s)
	}
	c.Dire(Machines, "nas")
	if s := c.Prendre(limite); s != Machines || len(limite.C) != 1 {
		t.Errorf("compte limité, sa machine : %q", s)
	}
	if len(admin.C) != 1 {
		t.Errorf("rafale : %d signaux", len(admin.C))
	}
	c.Quitter(admin)
	c.Prendre(admin)
	c.Dire(Tout, "")
	if c.Prendre(admin) != 0 {
		t.Error("page fermée encore prévenue")
	}
	var rien *Centre
	rien.Dire(Tout, "") // console de test sans centre
}

func TestAnnoncesConcurrentes(t *testing.T) {
	c := Nouveau()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				a := c.Abonner(nil)
				c.Dire(Alertes, "x")
				c.Prendre(a)
				c.Quitter(a)
			}
		})
	}
	wg.Wait()
	if len(c.abonnes) != 0 {
		t.Errorf("%d abonnés oubliés", len(c.abonnes))
	}
}
