// SPDX-License-Identifier: GPL-3.0-or-later

package ipamping

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	essais "mirador-stack/internal/sondes"
)

// fauxPing : remplace le ping le temps d'un test.
func fauxPing(t *testing.T, f func(ctx context.Context, ip net.IP) error) {
	ancien := pinger
	pinger = f
	t.Cleanup(func() { pinger = ancien })
}

// Scan : répondants dans l'ordre, 16 pings en même temps au plus, 1 s
// d'attente donnée à chaque ping.
func TestScanner(t *testing.T) {
	var enCours, pic atomic.Int32
	fauxPing(t, func(ctx context.Context, ip net.IP) error {
		n := enCours.Add(1)
		defer enCours.Add(-1)
		for {
			p := pic.Load()
			if n <= p || pic.CompareAndSwap(p, n) {
				break
			}
		}
		if fin, ok := ctx.Deadline(); !ok || time.Until(fin) > Attente {
			return errors.New("attente de plus de 1 s")
		}
		time.Sleep(2 * time.Millisecond)
		if ip[len(ip)-1]%10 == 0 { // .10, .20… répondent
			return nil
		}
		return errors.New("délai dépassé")
	})
	adresses, err := (&config.PingIPAM{Reseaux: []string{"192.168.1.0/24"}}).Adresses()
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Scanner(context.Background(), adresses)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep) != 25 || rep[0].String() != "192.168.1.10" || rep[24].String() != "192.168.1.250" {
		t.Errorf("répondants : %v", rep)
	}
	if p := pic.Load(); p > Simultanes || p < 2 {
		t.Errorf("%d pings en même temps (au plus %d)", p, Simultanes)
	}
	b := Lot(rep, time.Unix(100, 0))
	if b.Len() != 25 || b.Samples[0].Name != "mirador_ipam_ping_vu" || b.Samples[0].Labels[0] != metrics.L("adresse", "192.168.1.10") ||
		b.Samples[0].Value != 1 || len(b.Common) != 1 || b.Common[0] != metrics.L("job", "ipam_ping") {
		t.Errorf("lot : %+v %+v", b.Common, b.Samples[0])
	}
}

// Socket « ping » refusé : arrêt tout de suite, erreur rendue.
func TestScannerSansDroits(t *testing.T) {
	var appels atomic.Int32
	fauxPing(t, func(context.Context, net.IP) error {
		appels.Add(1)
		// Comme essais.PingAdresse : le refus du noyau est enveloppé.
		return fmt.Errorf("%w : %w", essais.ErrPingSansDroits, syscall.EACCES)
	})
	adresses, _ := (&config.PingIPAM{Reseaux: []string{"10.0.0.0/22"}}).Adresses()
	_, err := Scanner(context.Background(), adresses)
	if !errors.Is(err, essais.ErrPingSansDroits) {
		t.Fatalf("erreur : %v", err)
	}
	if n := appels.Load(); n > 2*Simultanes {
		t.Errorf("%d pings après le refus", n)
	}
}

// Tourner : un scan tout de suite, lot envoyé ; arrêt propre.
func TestTourner(t *testing.T) {
	fauxPing(t, func(_ context.Context, ip net.IP) error {
		if ip.Equal(net.ParseIP("10.9.0.5")) {
			return nil
		}
		return errors.New("rien")
	})
	ctx, fin := context.WithCancel(context.Background())
	var lots []*metrics.Batch
	go func() { time.Sleep(2 * time.Second); fin() }() // garde-fou
	Tourner(ctx, config.PingIPAM{Reseaux: []string{"10.9.0.0/24"}}, func(b *metrics.Batch) { lots = append(lots, b); fin() }, nil)
	if len(lots) != 1 || lots[0].Len() != 1 || lots[0].Samples[0].Labels[0].Value != "10.9.0.5" {
		t.Fatalf("lots : %v", lots)
	}
	// Réglage refusé : rien n'est fait.
	Tourner(context.Background(), config.PingIPAM{Reseaux: []string{"127.0.0.0/24"}}, func(*metrics.Batch) { t.Error("lot envoyé") }, nil)
}

// Vrai ping de la boucle locale (sauté si le socket « ping » est refusé
// sur la machine de test).
func TestPingBoucleLocale(t *testing.T) {
	rep, err := Scanner(context.Background(), []netip.Addr{netip.MustParseAddr("127.0.0.1")})
	if err != nil && strings.Contains(err.Error(), "ping impossible") {
		t.Skip("socket ping interdit sur cette machine : " + err.Error())
	}
	if err != nil || len(rep) != 1 {
		t.Fatalf("ping local : %v %v", rep, err)
	}
}

// Revue du 16/12, SPEC § 230.3 : une erreur d'ouverture du socket qui
// n'est pas un refus du noyau (trop de fichiers ouverts) n'arrête pas le
// scan : les autres adresses sont pinguées.
func TestScannerErreurPassagere(t *testing.T) {
	var appels atomic.Int32
	fauxPing(t, func(_ context.Context, ip net.IP) error {
		if appels.Add(1) == 1 {
			return fmt.Errorf("%w : %w", essais.ErrPingSansDroits, syscall.EMFILE)
		}
		return nil
	})
	adresses, _ := (&config.PingIPAM{Reseaux: []string{"10.0.0.0/28"}}).Adresses()
	vues, err := Scanner(context.Background(), adresses)
	if err != nil || len(vues) != len(adresses)-1 {
		t.Fatalf("scan arrêté par une erreur passagère : %d vues sur %d, %v", len(vues), len(adresses), err)
	}
	for _, e := range []error{syscall.EACCES, syscall.EPERM} {
		if !sansDroits(fmt.Errorf("%w : %w", essais.ErrPingSansDroits, e)) {
			t.Errorf("%v : pas vu comme un refus", e)
		}
	}
}
