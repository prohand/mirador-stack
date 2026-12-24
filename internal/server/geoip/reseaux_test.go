// SPDX-License-Identifier: GPL-3.0-or-later

package geoip

import (
	"compress/gzip"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestNomsReseaux(t *testing.T) {
	appels := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		appels++
		zw := gzip.NewWriter(w)
		defer zw.Close()
		for i := range 1200 {
			fmt.Fprintf(zw, "1.%d.%d.0,1.%d.%d.255,%d,\"Reseau \"\"%d\"\", Inc.\"\n", i/256, i%256, i/256, i%256, 1000+i, i)
		}
		fmt.Fprint(zw, "203.0.113.0,203.0.113.127,64500,\"Moitie\"\nligne abimee\n2001:db8::,2001:db8:0:ffff:ffff:ffff:ffff:ffff,64501,\"Six\"\n")
	}))
	defer srv.Close()
	b := &Base{Dossier: t.TempDir(), Journal: slog.New(slog.DiscardHandler), Adresse: srv.URL + "/%s", Reseaux: true}
	a := netip.MustParseAddr
	if r := b.NomsReseaux([]netip.Addr{a("1.0.5.9")}); len(r) != 0 {
		t.Errorf("sans base : %v", r)
	}
	// Jamais téléchargée : dès le deuxième tour, une minute après le démarrage.
	t0 := time.Now()
	b.Tour(context.Background(), t0, true)
	if appels != 0 {
		t.Fatal("téléchargement au démarrage")
	}
	b.Tour(context.Background(), t0.Add(time.Minute), true)
	if appels != 1 || b.Taille() == 0 {
		t.Fatalf("après 1 min : %d appel(s), %d octets", appels, b.Taille())
	}
	r := b.NomsReseaux([]netip.Addr{a("2001:db8:0:1::7"), a("203.0.113.200"), a("1.0.5.9"), a("::ffff:203.0.113.4"), a("0.0.0.1"), a("2a00::1"), {}})
	if r[a("1.0.5.9")] != (Reseau{1005, `Reseau "5", Inc.`}) || r[a("203.0.113.4")].Nom != "Moitie" || r[a("2001:db8:0:1::7")].AS != 64501 {
		t.Errorf("noms : %+v", r)
	}
	if r[a("203.0.113.200")].Nom != "" || r[a("0.0.0.1")].Nom != "" || r[a("2a00::1")].Nom != "" {
		t.Errorf("adresses hors base : %+v", r)
	}
	// Coupée : fichier effacé, plus de noms.
	b.Tour(context.Background(), time.Now(), false)
	if r := b.NomsReseaux([]netip.Addr{a("1.0.5.9")}); len(r) != 0 || b.Taille() != 0 {
		t.Errorf("base coupée : %v", r)
	}
}
