// SPDX-License-Identifier: GPL-3.0-or-later

package marche

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Unix(1_800_000_000, 0)

// TestMain : le programme d'essai se relance lui-même pour planter vraiment.
func TestMain(m *testing.M) {
	if d := os.Getenv("MARCHE_PLANTER"); d != "" {
		if err := NoterPlantages(d); err != nil {
			panic(err)
		}
		if _, _, err := Ouvrir(d, "0.56.0", time.Now()); err != nil {
			panic(err)
		}
		switch os.Getenv("MARCHE_COMMENT") {
		case "index":
			var l []int
			_ = l[len(os.Args)] //nolint:staticcheck // erreur voulue
		case "texte":
			panic("contenu d'un mail de bob@example.org")
		case "fatal": // « fatal error » : ne se rattrape pas
			defer func() { _ = recover() }()
			var v sync.Mutex
			libre := &v
			libre.Unlock()
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func planter(t *testing.T, dossier, comment string) {
	t.Helper()
	c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$") // #nosec G204 -- le programme d'essai lui-même
	c.Env = append(os.Environ(), "MARCHE_PLANTER="+dossier, "MARCHE_COMMENT="+comment)
	if out, err := c.CombinedOutput(); err == nil {
		t.Fatalf("%s : pas de plantage\n%s", comment, out)
	}
}

// Un vrai plantage : la cause est retrouvée au démarrage suivant.
func TestPlantage(t *testing.T) {
	for comment, voulu := range map[string]string{
		"index": "panic: runtime error: index out of range [2] with length 0 (marche.TestMain)",
		"texte": "panic (marche.TestMain)", // le texte, qui peut contenir une donnée, n'est pas repris
		"fatal": "fatal error (marche.TestMain)",
	} {
		d := t.TempDir()
		planter(t, d, comment)
		if err := NoterPlantages(d); err != nil {
			t.Fatal(err)
		}
		s, a, err := Ouvrir(d, "0.56.0", time.Now())
		if err != nil || a == nil {
			t.Fatalf("%s : %v %v", comment, a, err)
		}
		if a.Cause != Erreur || !strings.HasPrefix(a.Detail, voulu) || strings.Contains(a.Detail, "example.org") || !a.Imprevu() {
			t.Errorf("%s : %+v", comment, *a)
		}
		// Arrêt propre ensuite : l'ancienne trace ne sert plus.
		if err := s.Arreter(time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, a, _ = Ouvrir(d, "0.56.0", time.Now().Add(2*time.Second)); a == nil || a.Cause != Demande {
			t.Errorf("%s, arrêt suivant : %+v", comment, a)
		}
	}
}

func lancerSuivi(t *testing.T, d, version string, le time.Time) (*Suivi, *Arret) {
	t.Helper()
	s, a, err := Ouvrir(d, version, le)
	if err != nil {
		t.Fatal(err)
	}
	return s, a
}

func TestArrets(t *testing.T) {
	d := t.TempDir()
	boot := filepath.Join(t.TempDir(), "boot")
	ecrire := func(s string) {
		if err := os.WriteFile(boot, []byte(s+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	defer func(f string) { fichierBoot = f }(fichierBoot)
	fichierBoot = boot
	ecrire("a")
	s, a := lancerSuivi(t, d, "1", t0)
	if a != nil {
		t.Fatalf("premier démarrage : %+v", a)
	}
	_ = s.Arreter(t0.Add(time.Hour))
	s, a = lancerSuivi(t, d, "2", t0.Add(time.Hour+30*time.Second))
	if a == nil || a.Cause != Maj || a.Duree() != 30*time.Second || a.Version != "1" || a.Imprevu() {
		t.Fatalf("mise à jour : %+v", a)
	}
	// Arrêté net : l'heure est la dernière minute notée.
	_ = s.Vivant(t0.Add(3 * time.Hour))
	s, a = lancerSuivi(t, d, "2", t0.Add(3*time.Hour+5*time.Minute))
	if a.Cause != Inconnu || a.Duree() != 5*time.Minute || !a.Imprevu() {
		t.Fatalf("arrêt net : %+v", a)
	}
	// La machine a redémarré sans prévenir.
	_ = s.Vivant(t0.Add(4 * time.Hour))
	ecrire("b")
	s, a = lancerSuivi(t, d, "2", t0.Add(4*time.Hour+time.Minute))
	if a.Cause != Machine {
		t.Fatalf("machine : %+v", a)
	}
	// Horloge ou fichier faux : jamais avant le démarrage, ni dans le futur.
	_ = s.Vivant(t0.Add(900 * time.Hour))
	s, a = lancerSuivi(t, d, "2", t0.Add(5*time.Hour))
	if a.Duree() != 0 {
		t.Fatalf("horloge : %+v", a)
	}
	if l := s.Arrets(); len(l) != 4 || l[0].Repris != t0.Add(5*time.Hour).Unix() || l[3].Cause != Maj {
		t.Errorf("historique : %+v", l)
	}
}

// Un serveur qui plante en boucle : un message par heure.
func TestAnnoncer(t *testing.T) {
	d := t.TempDir()
	s, _ := lancerSuivi(t, d, "1", t0)
	messages, tus := 0, 0
	for i := range 40 {
		le := t0.Add(time.Duration(i) * 2 * time.Minute)
		s, _ = lancerSuivi(t, d, "1", le)
		if oui, n := s.Annoncer(le); oui {
			messages, tus = messages+1, n
		}
	}
	if messages != 2 || tus != 29 {
		t.Errorf("%d messages, %d passés sous silence", messages, tus)
	}
	if n := len(s.Arrets()); n != arretsMax {
		t.Errorf("%d arrêts gardés", n)
	}
}

func TestFichierAbime(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, nomEtat), []byte(`{"demarre":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, a := lancerSuivi(t, d, "1", t0); a != nil || len(s.Arrets()) != 0 {
		t.Errorf("fichier abîmé : %+v", a)
	}
	var nul *Suivi // écriture impossible au démarrage
	if nul.Arreter(t0) != nil || nul.Arrets() != nil {
		t.Error("suivi absent")
	}
}
