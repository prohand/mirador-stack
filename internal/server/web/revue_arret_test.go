// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bufio"
	"net"
	"net/http"
	"testing"
	"time"
)

// Revue du 29/11 (S4) : Shutdown n'annule pas les requêtes ; un flux en
// direct (SSE) ouvert retenait l'arrêt tout le délai (10 s), et Docker
// tuait le serveur avant l'écriture du bloc de logs en cours.
func TestRevueArretCoupeLesFlux(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	adr := l.Addr().String()
	_ = l.Close()
	annulee := make(chan struct{})
	flux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(": ouvert\n\n"))
		http.NewResponseController(w).Flush()
		<-r.Context().Done() // comme console/direct.go : attend la fin de la requête
		close(annulee)
	})
	s := Nouveau(Options{EcouteAgents: "127.0.0.1:0", EcouteInterface: adr, Journal: journalMuet(),
		Agents: http.NotFoundHandler(), Interface: flux})
	if err := s.Demarrer(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://" + adr + "/direct")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	debut := time.Now()
	s.Arreter(5 * time.Second)
	if d := time.Since(debut); d > 2*time.Second {
		t.Fatalf("arrêt retenu %v par un flux en direct", d)
	}
	select {
	case <-annulee:
	case <-time.After(time.Second):
		t.Fatal("le flux n'a pas vu l'arrêt")
	}
}
