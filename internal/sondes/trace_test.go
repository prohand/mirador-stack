// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

func TestHoteSonde(t *testing.T) {
	for _, c := range []struct {
		s    Sonde
		hote string
	}{
		{Sonde{Type: HTTP, Cible: "https://exemple.org:8443/sante"}, "exemple.org"},
		{Sonde{Type: TCP, Cible: "192.0.2.10:22"}, "192.0.2.10"},
		{Sonde{Type: TCP, Cible: "[2001:db8::1]:443"}, "2001:db8::1"},
		{Sonde{Type: DNS, Cible: "9.9.9.9"}, "9.9.9.9"},
		{Sonde{Type: Ping, Cible: "routeur.lan"}, "routeur.lan"},
		{Sonde{Type: "autre", Cible: "x"}, ""},
	} {
		if h := HoteSonde(c.s); h != c.hote {
			t.Errorf("%+v : %q, attendu %q", c.s, h, c.hote)
		}
	}
}

// Trace réelle vers la boucle locale (si le socket « ping » est permis) ;
// TRACE_CIBLE=adresse : vers une autre adresse (essai à la main).
func TestTracerLocal(t *testing.T) {
	cible := "127.0.0.1"
	if c := os.Getenv("TRACE_CIBLE"); c != "" {
		cible = c
	}
	tr := Tracer(context.Background(), Sonde{Type: Ping, Cible: cible}, Options{})
	if tr.Erreur == ErrPingSansDroits.Error() {
		t.Skip("socket ping interdit ici")
	}
	for _, s := range tr.Sauts {
		t.Logf("%2d %-16s %v", s.Num, s.Adresse, s.Duree)
	}
	if os.Getenv("TRACE_CIBLE") == "" && (!tr.Atteinte || len(tr.Sauts) != 1 || tr.Sauts[0].Adresse != "127.0.0.1") {
		t.Errorf("trace locale : %+v", tr)
	}
	// Adresse refusée : rien n'est envoyé.
	tr = Tracer(context.Background(), Sonde{Type: Ping, Cible: "127.0.0.1"}, Options{Refuser: func(net.IP) bool { return true }})
	if tr.Erreur == "" || len(tr.Sauts) != 0 {
		t.Errorf("adresse refusée : %+v", tr)
	}
	if v := ValeursTrace(Trace{Sauts: []Saut{{Num: 1, Adresse: "192.0.2.1"}, {Num: 2}}, Atteinte: true}); len(v) != 3 || v[1].Etiquettes[1][1] != "*" || v[0].Etiquettes[0][1] != "01" {
		t.Errorf("valeurs : %+v", v)
	}
}

// Déclenchement (SPEC § 248.8) : une trace au deuxième échec de suite, pas
// au troisième (une par IntervalleTraces), et une sur demande.
func TestTournerTrace(t *testing.T) {
	ctx, fin := context.WithCancel(context.Background())
	defer fin()
	maintenant, tracer := make(chan struct{}), make(chan struct{})
	traces, essais := make(chan Trace, 4), make(chan Resultat, 4)
	o := Options{Maintenant: maintenant, TracerMaintenant: tracer, Tracer: func(_ Sonde, tr Trace) { traces <- tr }}
	s := Sonde{Nom: "fermé", Type: TCP, Cible: "127.0.0.1:1"} // port fermé : échec immédiat
	go Tourner(ctx, s, o, func(_ Sonde, r Resultat) { essais <- r })
	attendre := func() Resultat {
		maintenant <- struct{}{}
		return <-essais
	}
	if r := attendre(); r.OK || r.EchecsSuite != 1 {
		t.Fatalf("premier essai : %+v", r)
	}
	select {
	case <-traces:
		t.Fatal("trace au premier échec")
	case <-time.After(200 * time.Millisecond):
	}
	attendre()
	select {
	case tr := <-traces:
		if tr.Cible != "127.0.0.1" {
			t.Errorf("trace : %+v", tr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("pas de trace au deuxième échec")
	}
	attendre()
	attendre()
	select {
	case <-traces:
		t.Fatal("deuxième trace automatique avant 15 min")
	case <-time.After(200 * time.Millisecond):
	}
	tracer <- struct{}{}
	select {
	case <-traces:
	case <-time.After(10 * time.Second):
		t.Fatal("pas de trace sur demande")
	}
}
