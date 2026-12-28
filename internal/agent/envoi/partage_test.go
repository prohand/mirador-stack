// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"context"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// serveurH2 : serveur HTTPS (HTTP/2) reconnu par l'agent, qui compte ses
// connexions. /attendre garde la réponse jusqu'à fin, comme la configuration.
func serveurH2(t *testing.T, fin <-chan struct{}) (string, *atomic.Int32) {
	t.Helper()
	var connexions atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/attendre" {
			w.WriteHeader(http.StatusOK)
			_ = http.NewResponseController(w).Flush()
			<-fin
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			connexions.Add(1)
		}
	}
	srv.EnableHTTP2 = true
	srv.StartTLS()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	avant := autorites.Swap(pool)
	t.Cleanup(func() { srv.Close(); autorites.Store(avant); partage.Store(nil) })
	return srv.URL, &connexions
}

// SPEC § 469 : métriques, logs et configuration sur une seule connexion, même
// quand une demande est gardée ouverte.
func TestConnexionPartagee(t *testing.T) {
	fin := make(chan struct{})
	url, connexions := serveurH2(t, fin)
	defer close(fin)
	for _, x := range []struct {
		partagee bool
		voulu    int32
	}{{false, 3}, {true, 1}} {
		connexions.Store(0)
		if x.partagee {
			PartagerConnexion()
		}
		r, err := (&http.Client{Transport: TransportServeur()}).Get(url + "/attendre")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		for range 2 { // métriques, logs
			e := NewExpediteur(NewFile(1<<20), Options{URL: url, Token: "x"})
			for range 3 {
				if err := e.envoyer(context.Background(), []byte("lot")); err != nil {
					t.Fatal(err)
				}
			}
		}
		if n := connexions.Load(); n != x.voulu {
			t.Errorf("partagée %v : %d connexions, %d attendues", x.partagee, n, x.voulu)
		}
	}
}

// Mémoire d'une connexion HTTP/2 ouverte (les deux bouts : serveur et agent) :
//
//	MESURE_CONNEXIONS=150 go test ./internal/agent/envoi -run TestMesureConnexions -v
func TestMesureConnexions(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("MESURE_CONNEXIONS"))
	if n == 0 {
		t.Skip("MESURE_CONNEXIONS=150 pour lancer la mesure")
	}
	fin := make(chan struct{})
	url, _ := serveurH2(t, fin)
	memoire := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc + m.StackInuse
	}
	avant := memoire()
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			r, err := (&http.Client{Transport: TransportServeur()}).Get(url + "/")
			if err != nil {
				t.Error(err)
				return
			}
			r.Body.Close()
		})
	}
	wg.Wait()
	time.Sleep(200 * time.Millisecond)
	t.Logf("%d connexions : %d Kio chacune, les deux bouts", n, (memoire()-avant)/uint64(n)>>10) // #nosec G115 -- mesure
	close(fin)
}
