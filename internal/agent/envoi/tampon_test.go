// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"
)

// transportEssai : faux transport HTTP. Il répond 204 tout de suite ; le
// corps est lu et fermé avant la réponse (synchrone) ou après, quand
// relache est fermé (comme le vrai transport quand le serveur répond avant
// la fin de l'envoi).
type transportEssai struct {
	synchrone bool
	relache   chan struct{}
	lu        chan []byte
}

func (t *transportEssai) RoundTrip(req *http.Request) (*http.Response, error) {
	lire := func() {
		b, _ := io.ReadAll(req.Body)
		_ = req.Body.Close()
		t.lu <- b
	}
	if t.synchrone {
		lire()
	} else {
		go func() { <-t.relache; lire() }()
	}
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
}

// envoyerUnLot : un lot envoyé par l'expéditeur, jusqu'à son retrait.
func envoyerUnLot(t *testing.T, f *File, tr *transportEssai) {
	t.Helper()
	e := NewExpediteur(f, Options{URL: "http://192.0.2.10/api/v1/write", Token: "token-de-test",
		Client: &http.Client{Transport: tr}, Journal: slog.New(slog.NewTextHandler(io.Discard, nil))})
	ctx, arreter := context.WithCancel(context.Background())
	defer func() { arreter(); e.Attendre(time.Second) }()
	go e.Tourner(ctx)
	f.Ajouter(bytes.Repeat([]byte("x"), 1000))
	fin := time.Now().Add(5 * time.Second)
	for e.Envoyes.Load() == 0 {
		if time.Now().After(fin) {
			t.Fatal("lot jamais envoyé")
		}
		time.Sleep(time.Millisecond)
	}
	for {
		if lots, _, _ := f.Etat(); lots == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// Revue du 16/12, SPEC § 230.3 : le tampon d'un lot n'est réutilisé
// (Prendre) qu'une fois son corps fermé par le transport HTTP.
func TestTamponPasRecycleEnCoursDeLecture(t *testing.T) {
	f := NewFile(1 << 20)
	_ = f.Prendre() // file de métriques : l'encodeur prend des tampons
	tr := &transportEssai{relache: make(chan struct{}), lu: make(chan []byte, 1)}
	envoyerUnLot(t, f, tr)
	if b := f.Prendre(); b != nil {
		t.Fatal("tampon rendu à l'encodeur alors que le transport le lit encore")
	}
	close(tr.relache)
	if b := <-tr.lu; len(b) != 1000 || b[0] != 'x' {
		t.Errorf("corps lu : %d octets", len(b))
	}
}

// Corps lu et fermé avant la réponse : le tampon sert encore (pas
// d'allocation de plus par cycle pour les métriques).
func TestTamponRecycleApresLecture(t *testing.T) {
	f := NewFile(1 << 20)
	_ = f.Prendre()
	tr := &transportEssai{synchrone: true, lu: make(chan []byte, 1)}
	envoyerUnLot(t, f, tr)
	if b := f.Prendre(); b == nil {
		t.Error("tampon libre pas réutilisé")
	}
}

// File de logs (aucun Prendre) : aucun tampon gardé après l'envoi.
func TestFileLogsSansTamponGarde(t *testing.T) {
	f := NewFile(1 << 20)
	tr := &transportEssai{synchrone: true, lu: make(chan []byte, 1)}
	envoyerUnLot(t, f, tr)
	f.mu.Lock()
	n := len(f.libres)
	f.mu.Unlock()
	if n != 0 {
		t.Errorf("%d tampon(s) gardé(s) par une file qui n'en prend jamais", n)
	}
}
