// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Revue du 17/12 : le client HTTP par défaut de l'envoi NetFlow ne suit
// pas les redirections (le token pouvait suivre une 307 vers une autre
// adresse, en http://).
func TestEnvoiNetflowSansRedirection(t *testing.T) {
	var ailleurs atomic.Int32
	autre := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ailleurs.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	defer autre.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, autre.URL+"/vol", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	e := &Expediteur{URL: srv.URL, Token: "jeton-essai", Journal: slog.New(slog.DiscardHandler), AttenteMin: time.Hour}
	e.Ajouter(resumeTest(0))
	ctx, arreter := context.WithCancel(context.Background())
	fini := make(chan struct{})
	go func() { e.Tourner(ctx); close(fini) }()
	essai := func() bool { return e.Echecs.Load() > 0 || e.Envoyes.Load() > 0 }
	for fin := time.Now().Add(5 * time.Second); !essai() && time.Now().Before(fin); {
		time.Sleep(5 * time.Millisecond)
	}
	arreter()
	<-fini
	if !essai() {
		t.Fatal("aucun essai d'envoi")
	}
	if n := ailleurs.Load(); n != 0 {
		t.Errorf("%d requête(s) suivie(s) vers l'autre adresse", n)
	}
	if e.EnFile() != 1 {
		t.Errorf("résumé non gardé après la redirection (%d en file)", e.EnFile())
	}
}

// Revue du 17/12 : horloge qui recule de plus d'une minute pendant une
// minute ouverte : la minute en cours est close tout de suite et le compte
// repart de l'heure du paquet (avant : tout le trafic du recul allait dans
// une seule minute, sans résumé pendant une heure). Un retard d'une minute
// au plus reste dans la minute en cours.
func TestHorlogeQuiRecule(t *testing.T) {
	var a Agregat
	f := []Flux{{Src: ip("192.168.1.20"), Dst: ip("1.1.1.1"), Octets: 10, Proto: 17, PortDst: 53}}
	a.Ajouter("fw", f, t0)
	if clos := a.Ajouter("fw", f, t0.Add(-time.Minute)); len(clos) != 0 {
		t.Fatalf("retard d'une minute : minute close %+v", clos)
	}
	recul := t0.Add(-time.Hour)
	clos := a.Ajouter("fw", f, recul)
	if len(clos) != 1 || clos[0].Debut != minute(t0) {
		t.Fatalf("recul d'une heure : %+v (attendu la minute en cours close)", clos)
	}
	// Ensuite, une minute par minute, à partir de l'heure du paquet.
	clos = a.Ajouter("fw", f, recul.Add(time.Minute))
	if len(clos) != 1 || clos[0].Debut != minute(recul) {
		t.Fatalf("minute suivante après le recul : %+v", clos)
	}
	if clos = a.Clore(recul.Add(2 * time.Minute)); len(clos) != 1 || clos[0].Debut != minute(recul.Add(time.Minute)) {
		t.Fatalf("clôture après le recul : %+v", clos)
	}
	// Recul pendant que rien n'est ouvert (juste après Clore) : même règle.
	var b Agregat
	b.Ajouter("fw", f, t0)
	b.Clore(t0.Add(time.Minute))
	b.Ajouter("fw", f, recul)
	if clos = b.Clore(recul.Add(time.Minute)); len(clos) != 1 || clos[0].Debut != minute(recul) {
		t.Fatalf("recul après une clôture : %+v", clos)
	}
}
