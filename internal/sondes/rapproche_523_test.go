// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"net"
	"testing"
	"time"
)

// SPEC § 523 : une panne est confirmée 20 s après le premier échec, puis
// revérifiée 8 s plus tard ; ensuite, rythme de la sonde.
func TestAttenteApres(t *testing.T) {
	for _, c := range []struct {
		echecs             int
		intervalle, attend time.Duration
	}{
		{0, time.Minute, time.Minute},
		{1, time.Minute, 20 * time.Second},
		{2, time.Minute, 8 * time.Second},
		{3, time.Minute, time.Minute},
		{40, time.Hour, time.Hour},
		{1, 10 * time.Second, 10 * time.Second}, // jamais plus lent que le rythme
		{2, 5 * time.Second, 5 * time.Second},
	} {
		if d := AttenteApres(c.echecs, c.intervalle); d != c.attend {
			t.Errorf("%d échecs, %v : %v au lieu de %v", c.echecs, c.intervalle, d, c.attend)
		}
	}
}

// Un essai de confirmation raté ne compte pas une seconde fois dans la
// disponibilité ; réussi, il compte ; les échecs de suite partent toujours.
func TestValeursEssaiRapproche(t *testing.T) {
	s := Sonde{Nom: "x", Type: TCP, Cible: "a:1"}
	v := Valeurs(s, Resultat{EchecsSuite: 2, Rapproche: true})
	if _, ok := v["mirador_sonde_succes"]; ok || v[SerieEchecsSuite] != 2 {
		t.Errorf("confirmation ratée : %v", v)
	}
	if _, ok := v["mirador_sonde_duree_secondes"]; !ok {
		t.Error("durée absente : la page Sondes lit l'heure de l'essai dessus")
	}
	if v = Valeurs(s, Resultat{OK: true, Rapproche: true}); v["mirador_sonde_succes"] != 1 {
		t.Errorf("confirmation réussie : %v", v)
	}
	if v = Valeurs(s, Resultat{EchecsSuite: 1}); v["mirador_sonde_succes"] != 0 || len(v) == 0 {
		t.Errorf("premier échec : %v", v)
	}
}

// Une sonde lancée pour de vrai : trois échecs rapprochés (rythme plus court
// que les délais), puis le retour, annoncé une seule fois.
func TestTournerRetour(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	adr := l.Addr().String()
	l.Close()
	s := Sonde{Nom: "zz", Type: TCP, Cible: adr, Intervalle: "1h"}
	ctx, fin := context.WithCancel(context.Background())
	defer fin()
	signal := make(chan struct{}, 1)
	faits := make(chan Resultat, 4)
	go Tourner(ctx, s, Options{Maintenant: signal}, func(_ Sonde, r Resultat) { faits <- r })
	essai := func() Resultat {
		t.Helper()
		signal <- struct{}{}
		select {
		case r := <-faits:
			return r
		case <-time.After(3 * time.Second):
			t.Fatal("essai non fait")
			return Resultat{}
		}
	}
	for i := 1; i <= 2; i++ {
		if r := essai(); r.OK || r.Rapproche || r.Retour {
			t.Fatalf("échec %d, demandé à la main : %+v", i, r)
		}
	}
	if l, err = net.Listen("tcp", adr); err != nil {
		t.Skip("port repris par un autre programme")
	}
	defer l.Close()
	if r := essai(); !r.OK || !r.Retour {
		t.Fatalf("retour non annoncé : %+v", r)
	}
	if r := essai(); !r.OK || r.Retour {
		t.Fatalf("retour annoncé deux fois : %+v", r)
	}
}
