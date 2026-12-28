// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// TestCrowdsecReel : contre un vrai CrowdSec d'essai, jamais le vôtre (il
// bannit et débannit). CROWDSEC_REEL=http://127.0.0.1:8080, compte « mirador »
// et CROWDSEC_MDP ; CROWDSEC_BLANCHE : une adresse d'une de ses listes blanches.
func TestCrowdsecReel(t *testing.T) {
	adresse := os.Getenv("CROWDSEC_REEL")
	if adresse == "" {
		t.Skip("CROWDSEC_REEL absent")
	}
	s, _ := banc(t)
	s.HTTP = &http.Client{Timeout: delai}
	regler(t, s, Reglage{Adresse: adresse, Compte: "mirador", Prive: true}, os.Getenv("CROWDSEC_MDP"))
	t0 := time.Now()
	c, err := s.client(t.Context(), s.liste()[0])
	if err != nil {
		t.Fatal(err)
	}
	// Alertes comme un agent les envoie : le profil de CrowdSec bannit 4 h.
	type m = map[string]any
	var ids []string
	const nb = 1500
	var l []m
	for i := range nb {
		ip, le := fmt.Sprintf("10.9.%d.%d", i>>8, i&255), t0.Add(-time.Duration(i)*7*time.Second).UTC()
		evts := []m{}
		for range 8 {
			evts = append(evts, m{"timestamp": le.Format(time.RFC3339), "meta": []m{{"key": "service", "value": "http"}, {"key": "http_path", "value": "/wp-login.php"}, {"key": "source_ip", "value": ip}}})
		}
		l = append(l, m{"scenario": "crowdsecurity/http-probing", "scenario_hash": "x", "scenario_version": "0.1", "message": "Ip " + ip, "capacity": 5, "leakspeed": "10s", "simulated": false, "remediation": true,
			"events_count": 8, "events": evts, "start_at": le.Format(time.RFC3339), "stop_at": le.Format(time.RFC3339), "source": m{"scope": "Ip", "value": ip, "ip": ip, "cn": "FR", "as_name": "Essai"}})
		if len(l) == 100 || i == nb-1 {
			if err := c.lireJSON(t.Context(), http.MethodPost, "/v1/alerts", l, &ids); err != nil {
				t.Fatal(err)
			}
			l = nil
		}
	}
	avant := time.Now()
	e := tour(t, s, time.Now())
	t.Logf("première lecture : %s, %d en cours, %+v", time.Since(avant), len(s.Actives(t0)), e.Erreur)
	if e.Erreur != "" || len(s.Actives(t0)) < nb {
		t.Fatalf("lecture : %q, %d bannis", e.Erreur, len(s.Actives(t0)))
	}
	avant = time.Now()
	tour(t, s, time.Now().Add(time.Minute))
	t.Logf("lecture d'une minute : %s", time.Since(avant))
	r, err := s.Alertes(t.Context(), Filtre{Valeur: "10.9.0.0"}, 0, 1)
	if err != nil || len(r) != 1 || len(r[0].Detail.Evenements) != 8 || r[0].Detail.Evenements[0].Le == 0 || r[0].Pays != "FR" || r[0].Detail.Evenements[0].Infos[1].Valeur != "/wp-login.php" {
		t.Errorf("alerte : %v %+v", err, r)
	}

	ip, plage := netip.MustParsePrefix("192.0.2.77/32"), netip.MustParsePrefix("2001:db8:1::/48")
	for _, x := range []netip.Prefix{ip, plage} {
		if err := s.Bannir(t.Context(), 0, Mesure{x, "ban", "essai réel", time.Hour}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	tour(t, s, time.Now().Add(2*time.Minute))
	for _, x := range []string{"192.0.2.77", "2001:db8:1::5"} {
		if d := s.Active(x, time.Now()); d == nil || d.Scenario != "mirador : essai réel" {
			t.Errorf("%s : %+v", x, d)
		}
	}
	for _, x := range []string{"192.0.2.77", plage.String()} {
		if n, err := s.Debannir(t.Context(), x); err != nil || n != 1 {
			t.Errorf("débannir %s : %d %v", x, n, err)
		}
	}
	tour(t, s, time.Now().Add(3*time.Minute))
	for _, x := range []string{"192.0.2.77", "2001:db8:1::5"} {
		if s.Active(x, time.Now()) != nil {
			t.Errorf("%s encore banni", x)
		}
	}
	if b := os.Getenv("CROWDSEC_BLANCHE"); b != "" {
		var p ErrPermise
		if err := s.Bannir(t.Context(), 0, Mesure{netip.MustParsePrefix(b + "/32"), "ban", "x", time.Hour}, t0); !errors.As(err, &p) || strings.TrimSpace(p.Raison) == "" {
			t.Errorf("liste blanche : %v", err)
		}
		if e := s.Etat(); len(e.Listes) == 0 || len(e.Listes[0].Lignes) == 0 {
			t.Errorf("listes : %+v %s", e.Listes, e.ListesErreur)
		}
	}
	// Effacer : refusé tant qu'elle bannit, puis pour de bon dans CrowdSec.
	l2, err := s.Alertes(t.Context(), Filtre{Valeur: "10.9.0.77"}, 0, 1)
	if err != nil || len(l2) != 1 {
		t.Fatal(len(l2), err)
	}
	id := []int64{l2[0].ID}
	if _, err := s.Effacer(t.Context(), id, time.Now()); !errors.Is(err, errEncoreBannie) {
		t.Errorf("encore bannie : %v", err)
	}
	if _, err := s.Debannir(t.Context(), "10.9.0.77"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Effacer(t.Context(), id, time.Now().Add(3*time.Minute)); n != 1 || err != nil {
		t.Errorf("effacer : %d %v", n, err)
	}
	if _, err := c.une(t.Context(), id[0]); !errors.Is(err, errAbsent) {
		t.Errorf("encore dans CrowdSec : %v", err)
	}
	// Un captcha est bien une décision de ce genre dans CrowdSec.
	if err := s.Bannir(t.Context(), 0, Mesure{netip.MustParsePrefix("10.99.9.9/32"), "captcha", "essai réel", time.Hour}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if d := s.Active("10.99.9.9", time.Now()); d == nil || d.Genre != "captcha" {
		t.Errorf("captcha : %+v", d)
	}
	_, _ = s.Debannir(t.Context(), "10.99.9.9")
}
