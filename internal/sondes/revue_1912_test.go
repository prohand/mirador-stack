// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Retour du 19/12 (SPEC § 244) : trois échos par essai, perte relevée,
// temps de réponse = aller-retour moyen (pas les 400 ms entre les échos).
func TestPingTroisEchos(t *testing.T) {
	r := Essayer(context.Background(), Sonde{Type: Ping, Cible: "127.0.0.1"}, Options{})
	if !r.OK && strings.Contains(r.Erreur, "ping impossible") {
		t.Skip("socket ping interdit sur cette machine : " + r.Erreur)
	}
	if !r.OK || r.Ping.Envoyes != PingsParEssai || r.Ping.Recus != PingsParEssai {
		t.Fatalf("ping : %+v", r)
	}
	if r.Duree > 100*time.Millisecond {
		t.Errorf("durée %s : l'aller-retour moyen est attendu, pas la durée de l'essai", r.Duree)
	}
	v := Valeurs(Sonde{Type: Ping}, r)
	if p, ok := v["mirador_sonde_perte_ratio"]; !ok || p != 0 {
		t.Errorf("perte : %v", v)
	}
	if (MesurePing{Envoyes: 3, Recus: 2}).Perte() < 0.33 {
		t.Error("perte d'un écho sur trois")
	}
}

// Nom avec IPv4 et IPv6 : la seconde famille est essayée si la première
// n'est pas permise ou ne répond pas.
func TestPingDeuxFamilles(t *testing.T) {
	ips := []net.IPAddr{{IP: net.ParseIP("::1")}, {IP: net.ParseIP("2001:db8::2")}, {IP: net.ParseIP("127.0.0.1")}}
	c := adressesPing(ips)
	if len(c) != 2 || !c[0].Equal(net.ParseIP("::1")) || !c[1].Equal(net.ParseIP("127.0.0.1")) {
		t.Fatalf("candidats : %v", c)
	}
	sansV6 := Options{Refuser: func(ip net.IP) bool { return ip.To4() == nil }}
	ctx, fin := context.WithTimeout(context.Background(), Delai)
	defer fin()
	m, err := essaiPing(ctx, "localhost", sansV6)
	if err != nil && strings.Contains(err.Error(), "ping impossible") {
		t.Skip("socket ping interdit sur cette machine")
	}
	if err != nil || m.Recus == 0 {
		t.Fatalf("repli sur l'IPv4 attendu : %v %+v", err, m)
	}
}

// Texte interdit (HTTP) : échec si la page le contient, message fixe.
func TestContenuInterdit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<h1>Site en maintenance</h1>"))
	}))
	defer srv.Close()
	s := Sonde{Nom: "site", Type: HTTP, Cible: srv.URL, Depuis: "serveur", ContenuInterdit: "maintenance"}
	if err := s.Valider(); err != nil {
		t.Fatal(err)
	}
	if r := Essayer(context.Background(), s, Options{}); r.OK || r.Erreur != "texte interdit présent dans la page" {
		t.Fatalf("texte interdit : %+v", r)
	}
	s.ContenuInterdit = "erreur"
	if r := Essayer(context.Background(), s, Options{}); !r.OK {
		t.Fatalf("texte absent : %+v", r)
	}
	if err := (&Sonde{Nom: "p", Type: TCP, Cible: "a:22", Depuis: "lan", ContenuInterdit: "x"}).Valider(); err == nil {
		t.Error("texte interdit sur une sonde TCP accepté")
	}
}

// Adresse attendue (DNS) écrite autrement que la réponse : même adresse.
func TestDNSAdresseEcriteAutrement(t *testing.T) {
	s := Sonde{Type: DNS, Cible: serveurDNS(t), Question: "nas.lan", Contenu: "::ffff:192.168.1.10"}
	if r := Essayer(context.Background(), s, Options{}); !r.OK {
		t.Fatalf("adresse IPv4 écrite en IPv6 : %+v", r)
	}
}

// Essais ratés de suite : comptés par Tourner, remis à zéro par un succès.
func TestEchecsSuite(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	adr := l.Addr().String()
	l.Close() // port fermé : connexion refusée
	s := Sonde{Nom: "zz", Type: TCP, Cible: adr, Intervalle: "1h"}
	ctx, fin := context.WithCancel(context.Background())
	defer fin()
	signal := make(chan struct{}, 1)
	faits := make(chan Resultat, 4)
	go Tourner(ctx, s, Options{Maintenant: signal}, func(_ Sonde, r Resultat) { faits <- r })
	for attendu := 1; attendu <= 2; attendu++ {
		signal <- struct{}{}
		select {
		case r := <-faits:
			if r.OK || r.EchecsSuite != attendu || Valeurs(s, r)["mirador_sonde_echecs_suite"] != float64(attendu) {
				t.Fatalf("essai %d : %+v", attendu, r)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("essai non fait")
		}
	}
}
