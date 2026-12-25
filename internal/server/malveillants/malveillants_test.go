// SPDX-License-Identifier: GPL-3.0-or-later

package malveillants

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestListes(t *testing.T) {
	corps := map[string]string{
		"/drop4": `{"cidr":"203.0.113.0/24","sblid":"SBL1"}` + "\n" + `{"type":"metadata","timestamp":1}`,
		"/drop6": `{"cidr":"2001:db8::/32"}`,
		"/all":   "# commentaire\n203.0.113.7\n198.51.100.9\n10.0.0.1\n127.0.0.1\n0.0.0.0/0\npas une adresse\n2001:db8:1::5\n198.51.100.9\n",
		"/court": "<html>panne</html>",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, ok := corps[r.URL.Path]; ok {
			fmt.Fprint(w, c)
			return
		}
		http.Error(w, "non", http.StatusNotFound)
	}))
	defer srv.Close()
	l := &Liste{Dossier: t.TempDir(), Client: srv.Client(), Journal: slog.New(slog.DiscardHandler), Sources: []Source{
		{Cle: "a", Nom: "A", URL: srv.URL + "/drop4", URL6: srv.URL + "/drop6", JSON: true, Sortie: true},
		{Cle: "b", Nom: "B", URL: srv.URL + "/all", Mini: 2},
		{Cle: "c", Nom: "C", URL: srv.URL + "/court", Mini: 1},
		{Cle: "d", Nom: "D", URL: srv.URL + "/absente"},
	}}
	ctx, t0 := context.Background(), time.Now()
	l.Tour(ctx, t0, false)
	if l.Actives() {
		t.Fatal("téléchargé sans le réglage")
	}
	l.Tour(ctx, t0, true)
	verifier := func(l *Liste) {
		t.Helper()
		for ip, veut := range map[string]string{"203.0.113.7": "A,B true", "203.0.113.8": "A true", "198.51.100.9": "B false", "::ffff:198.51.100.9": "B false",
			"2001:db8:1::5": "A,B true", "2001:db9::1": " false", "10.0.0.1": " false", "8.8.8.8": " false", "127.0.0.1": " false"} {
			noms, sortie := l.Chercher(netip.MustParseAddr(ip))
			if got := strings.Join(noms, ",") + fmt.Sprintf(" %v", sortie); got != veut {
				t.Errorf("%s : %q, attendu %q", ip, got, veut)
			}
		}
	}
	verifier(l)
	es := l.Etats()
	if es[0].N != 2 || es[1].N != 4 || es[2].Erreur == "" || es[3].Erreur == "" || es[1].Erreur != "" {
		t.Errorf("états : %+v", es)
	}
	// Liste vidée chez l'éditeur : l'ancienne reste ; relue au redémarrage.
	corps["/all"] = ""
	l.Demander()
	l.Tour(ctx, t0.Add(time.Hour), true)
	verifier(l)
	n := &Liste{Dossier: l.Dossier, Client: srv.Client(), Journal: l.Journal, Sources: l.Sources}
	n.charger()
	verifier(n)
	l.Tour(ctx, t0.Add(2*time.Hour), false)
	if d, _ := os.ReadDir(l.Dossier); len(d) != 0 || l.Actives() {
		t.Errorf("reste après la case décochée : %v", d)
	}
	var vide *Liste
	if noms, _ := vide.Chercher(netip.MustParseAddr("203.0.113.7")); noms != nil || vide.Actives() {
		t.Error("liste absente")
	}
}
