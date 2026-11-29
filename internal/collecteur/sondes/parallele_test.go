// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// fausseSonde : remplace la vraie sonde ; compte les sondes en cours.
func fausseSonde(t *testing.T, f func(ctx context.Context, s config.Sonde) (Resultat, error)) {
	sonder = f
	t.Cleanup(func() { sonder = Sonder })
}

func listeSondes(n int) []config.Sonde {
	var out []config.Sonde
	for i := 0; i < n; i++ {
		out = append(out, config.Sonde{Machine: "eq" + strconv.Itoa(i), Adresse: "192.168.9." + strconv.Itoa(i+1) + ":443"})
	}
	return out
}

// Revue du 29/11 (A5) : 8 sondes à la fois au plus, un lot par sonde,
// échecs écrits une seule fois au journal.
func TestSondesEnParallele(t *testing.T) {
	var enCours, maxi atomic.Int32
	fausseSonde(t, func(ctx context.Context, s config.Sonde) (Resultat, error) {
		n := enCours.Add(1)
		for {
			m := maxi.Load()
			if n <= m || maxi.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond) // VLAN lent
		enCours.Add(-1)
		return Resultat{Duree: 50 * time.Millisecond}, errors.New("délai dépassé")
	})
	var lots atomic.Int32
	var journal bytes.Buffer
	var muJ sync.Mutex
	p := &passage{envoyer: func(b *metrics.Batch) {
		if b.Len() == 0 || b.Common[0].Value == "" {
			t.Errorf("lot vide ou sans instance")
		}
		lots.Add(1)
	}, journal: slog.New(slog.NewTextHandler(&verrouille{w: &journal, mu: &muJ}, nil)), echecs: map[string]string{}}

	debut := time.Now()
	p.passer(context.Background(), listeSondes(32))
	duree := time.Since(debut)
	// 32 sondes de 50 ms : 1,6 s une par une, ~200 ms par 8.
	if duree > 800*time.Millisecond {
		t.Errorf("passage trop long : %v (sondes une par une ?)", duree)
	}
	if m := maxi.Load(); m > paralleles || m < 2 {
		t.Errorf("sondes en même temps : %d (attendu 2 à %d)", m, paralleles)
	}
	if n := lots.Load(); n != 32 {
		t.Errorf("lots envoyés : %d, attendu 32", n)
	}
	// Deuxième passage, même erreur : rien de plus au journal.
	p.passer(context.Background(), listeSondes(32))
	muJ.Lock()
	lignes := strings.Count(journal.String(), "sonde de certificat en échec")
	muJ.Unlock()
	if lignes != 32 {
		t.Errorf("lignes au journal : %d, attendu 32 (une par sonde)", lignes)
	}
}

// Revue du 29/11 (A5) : arrêt demandé pendant un passage : Tourner rend la
// main sans attendre les autres sondes, et rien n'est envoyé (pas de faux
// échec).
func TestSondesArretPropre(t *testing.T) {
	var lancees atomic.Int32
	fausseSonde(t, func(ctx context.Context, s config.Sonde) (Resultat, error) {
		lancees.Add(1)
		<-ctx.Done() // équipement muet jusqu'à l'arrêt
		return Resultat{}, ctx.Err()
	})
	var lots atomic.Int32
	ctx, arreter := context.WithCancel(context.Background())
	fini := make(chan struct{})
	go func() {
		Tourner(ctx, listeSondes(100), func(*metrics.Batch) { lots.Add(1) }, nil)
		close(fini)
	}()
	time.Sleep(50 * time.Millisecond)
	arreter()
	select {
	case <-fini:
	case <-time.After(2 * time.Second):
		t.Fatal("Tourner ne rend pas la main après l'arrêt")
	}
	if n := lancees.Load(); n > paralleles {
		t.Errorf("sondes lancées : %d (au plus %d en même temps)", n, paralleles)
	}
	if n := lots.Load(); n != 0 {
		t.Errorf("lots envoyés après l'arrêt : %d", n)
	}
}

// verrouille : journal partagé par les sondes (écritures sous verrou).
type verrouille struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (v *verrouille) Write(p []byte) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.w.Write(p)
}
