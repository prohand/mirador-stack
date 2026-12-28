// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestReglageAuto(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	f := &fauxDNS{noms: map[string][]string{
		"autoconfig.a.example": {"203.0.113.7"}, "autodiscover.a.example": {"198.51.100.1"},
		"srv:_autodiscover._tcp.b.example": {"mail.example.org."},
		"autoconfig.c.example":             {"panne"}, "autodiscover.c.example": {"10.0.0.2"},
	}}
	s := &Suivi{DNS: f}
	serveurs := map[string]ServeurMail{"mail.example.org": {Regle: true, Adresses: map[string]Point{"203.0.113.7": {Etat: OK}}}}
	ici := Domaine{Recoit: true, Releve: map[string]string{"MX": "mail.example.org, secours.example.net"}}
	for _, x := range []struct {
		d               string
		x               Domaine
		conf, dec, etat string
		muet            bool
		lignes          int
	}{
		{"a.example", ici, "mène à votre serveur", autoAilleurs, OK, false, 0},
		{"b.example", ici, autoAbsent, "écrit dans le DNS (SRV)", Inconnu, false, 1},
		{"c.example", ici, pasDeReponse, "adresse privée vue d'ici : pas vérifié", Inconnu, true, 0},
		{"d.example", ici, autoAbsent, autoAbsent, Inconnu, false, 2},
		{"e.example", Domaine{Recoit: true, Releve: map[string]string{"MX": "mx.autre.example"}}, "", "", Inconnu, false, 0},
	} {
		conf, dec, muet := s.reglageAuto(t.Context(), x.d, x.x, Domaine{}, serveurs, t0)
		if conf.Texte != x.conf || dec.Texte != x.dec || conf.Etat != x.etat || muet != x.muet {
			t.Errorf("%s : %+v %+v %v", x.d, conf, dec, muet)
		}
		l := Domaine{Autoconfig: conf, Autodiscover: dec}.LignesAuto(x.d, "mail.example.org")
		if len(l) != x.lignes || len(l) > 0 && l[0] != (Ligne{Nom: "autoconfig." + x.d, Type: "CNAME", Valeur: "mail.example.org"}) {
			t.Errorf("%s : %+v", x.d, l)
		}
	}
	// DNS muet : la réponse d'hier reste.
	avant := Domaine{Autoconfig: Point{Etat: OK, Texte: "mène à votre serveur", Vu: t0.Unix() - 86400}}
	if conf, _, _ := s.reglageAuto(t.Context(), "c.example", ici, avant, serveurs, t0); conf != avant.Autoconfig {
		t.Error(conf)
	}
}

func TestEnvoi(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	inverses := map[string][]string{"203.0.113.8": {"relais.example.org."}, "203.0.113.9": {"faux.example.org."}}
	s := &Suivi{DNS: &fauxDNS{noms: map[string][]string{"relais.example.org": {"203.0.113.8"}, "faux.example.org": {"198.51.100.1"}}},
		Envoi: func(context.Context) []string {
			return []string{"203.0.113.7", "203.0.113.8", "203.0.113.9", "203.0.113.10"}
		},
		Inverse: func(_ context.Context, a string) ([]string, error) {
			if l := inverses[a]; l != nil {
				return l, nil
			}
			return nil, &net.DNSError{IsNotFound: true}
		}}
	serveurs := map[string]ServeurMail{"mail.example.org": {Regle: true, Adresses: map[string]Point{"203.0.113.7": {Etat: OK}}}}
	m, muet := s.envoi(t.Context(), serveurs, nil, t0)
	etats := map[string]string{}
	for a, p := range m {
		etats[a] = p.Etat
	}
	if muet || !reflect.DeepEqual(etats, map[string]string{"203.0.113.8": OK, "203.0.113.9": Attention, "203.0.113.10": Erreur}) {
		t.Errorf("%+v %v", m, muet)
	}
	s.Inverse = func(context.Context, string) ([]string, error) { return nil, &net.DNSError{IsTimeout: true} }
	if n, muet := s.envoi(t.Context(), serveurs, m, t0.Add(time.Hour)); !muet || !reflect.DeepEqual(n, m) {
		t.Errorf("DNS muet : %+v", n)
	}
	if n := (Resultats{Serveurs: serveurs}).Principal(); n != "mail.example.org" {
		t.Error(n)
	}
}
