// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func sondesHetrix(n int) string {
	var s strings.Builder
	for i := range n {
		fmt.Fprintf(&s, "45.60.%d.7\n", i)
	}
	return s.String()
}

func TestLireHetrix(t *testing.T) {
	ips, err := lireHetrix("# liste\r\n" + strings.ReplaceAll(sondesHetrix(30), "\n", "\r\n") + "\n45.60.0.7\n2a00:1:2::3")
	if err != nil || len(ips) != 31 {
		t.Fatalf("%d adresses, %v", len(ips), err)
	}
	for nom, x := range map[string]string{
		"vide": "", "trop courte": sondesHetrix(5), "page web": "<html>" + sondesHetrix(30), "réseau": sondesHetrix(30) + "0.0.0.0/0",
		"locale": sondesHetrix(30) + "192.168.1.1", "nulle": sondesHetrix(30) + "0.0.0.0", "zone": sondesHetrix(30) + "2a00::1%eth0",
		"deux mots": sondesHetrix(30) + "wk1 45.1.1.1",
	} {
		if ips, err := lireHetrix(x); err == nil {
			t.Errorf("%s : acceptée (%d)", nom, len(ips))
		}
	}
	var trop strings.Builder
	for i := range maxHetrix + 1 {
		fmt.Fprintf(&trop, "45.61.%d.%d\n", i/250, i%250+1)
	}
	if _, err := lireHetrix(trop.String()); err == nil {
		t.Error("liste énorme acceptée")
	}
}

// La case protège les sondes, même celles déjà publiées ; un téléchargement
// raté garde la dernière liste (SPEC § 329).
func TestBlocageHetrix(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := context.Background(), b.h.maintenant()
	corps, lectures := sondesHetrix(30), 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		lectures++
		if corps == "" {
			http.Error(w, "panne", http.StatusBadGateway)
			return
		}
		fmt.Fprint(w, corps)
	}))
	defer srv.Close()
	b.c.suiviHetrix.url, b.c.suiviHetrix.client = srv.URL, srv.Client()

	r := blocageDefaut()
	r.Actif = true
	r.Ajouts = []AjoutBlocage{{IP: "45.60.3.7", Jusqu: toujoursBlocage, Par: "admin"}, {IP: "45.7.7.7", Jusqu: toujoursBlocage, Par: "admin"}}
	r.Plages = []AjoutBlocage{{IP: "45.60.4.0/24", Jusqu: toujoursBlocage, Par: "admin"}}
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	publiees := func() string {
		t.Helper()
		r := b.c.lireBlocage(ctx)
		l, err := b.c.listeBlocage(ctx, r, m)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(l.Publiees, l.Plages)
	}
	b.c.tourHetrix(ctx, m)
	if x := publiees(); lectures != 0 || x != "[45.60.3.7 45.7.7.7] [45.60.4.0/24]" {
		t.Fatalf("case décochée : %d lectures, %s", lectures, x)
	}

	// Cochée depuis la page.
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"reglages"}, "actif": {"1"}, "hetrix": {"1"},
		"min_pare_feux": {"2"}, "min_blocages": {"500"}, "min_ssh": {"20"}, "jours": {"7"}})
	if !b.c.lireBlocage(ctx).Hetrix {
		t.Fatal("case pas enregistrée")
	}
	page := func(adresse string) string {
		_, s, _ := b.get(cl, "/blocked-flows?vue=blocage&adresse="+adresse)
		return s
	}
	if !strings.Contains(page(""), "téléchargement dans la minute") {
		t.Error("attente pas dite")
	}
	b.c.tourHetrix(ctx, m)
	b.c.tourHetrix(ctx, m.Add(time.Minute)) // déjà faite aujourd'hui
	if x := publiees(); lectures != 1 || x != "[45.7.7.7] []" {
		t.Fatalf("case cochée : %d lectures, %s", lectures, x)
	}
	if s := page("45.60.3.7"); !strings.Contains(s, "sonde HetrixTools") || !strings.Contains(s, "30 adresses, ") {
		t.Error("état ou raison absents de la page")
	}

	// Le lendemain, panne : liste gardée, nouvel essai une heure plus tard.
	corps = ""
	m2 := m.Add(25 * time.Hour)
	b.c.tourHetrix(ctx, m2)
	b.c.tourHetrix(ctx, m2.Add(time.Minute))
	if x := publiees(); lectures != 2 || x != "[45.7.7.7] []" {
		t.Fatalf("panne : %d lectures, %s", lectures, x)
	}
	if s := page(""); !strings.Contains(s, "réponse 502") {
		t.Error("panne pas dite sur la page")
	}
	corps = strings.Replace(sondesHetrix(30), "45.60.3.7", "45.60.200.7", 1)
	b.c.tourHetrix(ctx, m2.Add(61*time.Minute))
	if x := publiees(); lectures != 3 || !strings.HasPrefix(x, "[45.60.3.7 45.7.7.7]") {
		t.Fatalf("liste changée : %d lectures, %s", lectures, x)
	}

	// Gardée après un redémarrage.
	b.c.suiviHetrix.lue, b.c.suiviHetrix.liste = false, listeHetrix{}
	if l, err := b.c.hetrix(ctx); err != nil || len(l.IPs) != 30 || l.IPs[29] != netip.MustParseAddr("45.60.200.7") {
		t.Errorf("relue : %+v, %v", l, err)
	}
}
