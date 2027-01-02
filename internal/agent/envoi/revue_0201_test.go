// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/atomique"
)

// L'heure de la machine bondit de deux jours : les lots en attente (mémoire
// et disque) restent. Après 24 h vraiment passées, ils sont jetés.
func TestSautHorlogeGardeLeTampon(t *testing.T) {
	mur := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	var passe time.Duration
	f := NewFile(100)
	f.maintenant = func() time.Time { return mur }
	f.ecoule = func(time.Time) time.Duration { return passe }
	f.LimiterAge(AgeMaxMetriques)
	d, err := OuvrirDebord(t.TempDir(), 1000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	f.AvecDisque(d)
	for i := range 3 { // le premier déborde sur disque
		f.Ajouter(bytes.Repeat([]byte{byte(i + 1)}, 40))
	}
	mur, passe = mur.Add(48*time.Hour), passe+15*time.Second
	if f.Premier() == nil || f.Perimes() != 0 || f.LotsDisque() != 1 {
		t.Fatalf("saut d'horloge : %d lots jetés", f.Perimes())
	}
	// Un lot écrit après le saut porte l'heure de la machine : il ne paraît
	// pas vieux de deux jours au prochain démarrage.
	f.Ajouter(bytes.Repeat([]byte{4}, 40))
	infos, _ := os.ReadDir(d.Dossier)
	info, err := infos[len(infos)-1].Info()
	if err != nil || mur.Sub(info.ModTime()).Abs() > time.Minute {
		t.Errorf("date du fichier : %v (%v)", info.ModTime(), err)
	}
	mur, passe = mur.Add(25*time.Hour), passe+25*time.Hour
	if f.Premier() != nil || f.Perimes() != 4 {
		t.Errorf("après 25 h : %d lots jetés, 4 attendus", f.Perimes())
	}
}

// Disque plein avant le quota : le plus ancien laisse la place au récent.
func TestDisquePleinGardeLeRecent(t *testing.T) {
	d, err := OuvrirDebord(t.TempDir(), 1<<20, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	d.poser = func(c string, b []byte, p os.FileMode) error {
		if d.Lots() >= 3 {
			return &os.PathError{Op: "write", Path: c, Err: syscall.ENOSPC}
		}
		return atomique.Ecrire(c, b, p)
	}
	for i := range 6 {
		_, jetes, err := d.ecrire(fmt.Appendf(nil, "lot %d", i), 1)
		if err != nil || (i >= 3) != (jetes == 1) {
			t.Fatalf("lot %d : %d jetés, %v", i, jetes, err)
		}
	}
	if b, _, _ := d.premier(); string(b) != "lot 3" {
		t.Errorf("plus ancien gardé : %q", b)
	}
	// Disque plein pour une autre raison (rien à retirer) : une erreur, sans boucle.
	d.poser = func(c string, _ []byte, _ os.FileMode) error {
		return &os.PathError{Op: "write", Path: c, Err: syscall.EROFS}
	}
	if _, _, err := d.ecrire([]byte("x"), 1); err == nil || d.Lots() != 3 {
		t.Errorf("lecture seule : err %v, %d lots gardés", err, d.Lots())
	}
}

// EnEchec : vrai tant que le serveur ne répond pas, faux dès qu'un lot passe.
func TestEnEchec(t *testing.T) {
	ok := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case <-ok:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer s.Close()
	f := NewFile(1000)
	e := NewExpediteur(f, Options{URL: s.URL, AttenteMin: time.Millisecond, AttenteMax: 5 * time.Millisecond,
		Client: s.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil))})
	ctx, arreter := context.WithCancel(context.Background())
	defer arreter()
	go e.Tourner(ctx)
	f.Ajouter([]byte("lot"))
	attendre := func(voulu bool) {
		t.Helper()
		for fin := time.Now().Add(10 * time.Second); e.EnEchec() != voulu; time.Sleep(time.Millisecond) {
			if time.Now().After(fin) {
				t.Fatalf("EnEchec : %v attendu", voulu)
			}
		}
	}
	attendre(true)
	close(ok)
	attendre(false)
}
