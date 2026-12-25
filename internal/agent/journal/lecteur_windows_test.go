// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Essai réel du lecteur des journaux d'événements (CI Windows) : un
// événement écrit dans Application (source déclarée pour le test, droits
// d'administrateur du runner) doit être relu, avec son texte et son niveau.

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc/eventlog"
)

func TestLecteurEvenementsReel(t *testing.T) {
	const source = "mirador-agent-test"
	if err := eventlog.InstallAsEventCreate(source, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil &&
		!strings.Contains(err.Error(), "exists") {
		t.Skipf("source d'événements impossible à déclarer (droits ?) : %v", err)
	}
	defer eventlog.Remove(source)

	curseur := filepath.Join(t.TempDir(), "curseur")
	l := NewLecteur(Options{FichierCurseur: curseur})
	ctx, arreter := context.WithCancel(context.Background())
	var mu sync.Mutex
	var vues []Entree
	fini := make(chan struct{})
	go func() {
		l.Tourner(ctx, func(e *Entree) {
			mu.Lock()
			vues = append(vues, *e)
			mu.Unlock()
		})
		close(fini)
	}()
	time.Sleep(2 * time.Second) // positions de départ prises (fin des journaux)

	j, err := eventlog.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	marque := "essai mirador " + time.Now().Format("150405.000")
	if err := j.Warning(42, marque); err != nil {
		t.Fatal(err)
	}
	j.Close()

	limite := time.Now().Add(20 * time.Second)
	var trouve *Entree
	for trouve == nil && time.Now().Before(limite) {
		time.Sleep(time.Second)
		mu.Lock()
		for i := range vues {
			if strings.Contains(vues[i].Message, marque) {
				trouve = &vues[i]
			}
		}
		mu.Unlock()
	}
	arreter()
	<-fini
	if trouve == nil {
		t.Fatalf("événement non relu (%d lus, %d illisibles)", l.Lignes.Load(), l.Illisibles.Load())
	}
	if trouve.Niveau() != "warning" || trouve.Unite != source || trouve.Ident != "Application" || !strings.HasPrefix(trouve.Message, "[42] ") {
		t.Errorf("entrée : %+v", *trouve)
	}
	// Position enregistrée à l'arrêt, relue au démarrage suivant.
	l2 := NewLecteur(Options{FichierCurseur: curseur})
	if _, ok := l2.position("Application"); !ok {
		t.Error("position de Application non enregistrée")
	}
}

// TestJournalSecurite (CI Windows, administrateur) : la requête du journal
// de sécurité est acceptée par Windows, et un compte créé est relu.
func TestJournalSecurite(t *testing.T) {
	l := NewLecteur(Options{FichierCurseur: filepath.Join(t.TempDir(), "curseur")})
	n, err := l.dernierNumero(CanalSecurite)
	if err != nil {
		t.Skipf("journal de sécurité illisible (droits ?) : %v", err)
	}
	r, _, err := procEvtCreateRenderContext.Call(0, 0, evtRenderContextSystem)
	if r == 0 {
		t.Fatal(err)
	}
	l.contexte = r
	defer fermer(r)
	l.fixer(CanalSecurite, n)
	const compte = "mirador-essai"
	_ = exec.Command("auditpol", "/set", "/subcategory:{0CCE9235-69AE-11D9-BED3-505054503030}", "/success:enable").Run()
	if s, err := exec.Command("net", "user", compte, "Mir4dor!Essai-26", "/add").CombinedOutput(); err != nil {
		t.Skipf("compte d'essai impossible : %v %s", err, s)
	}
	defer func() { _ = exec.Command("net", "user", compte, "/delete").Run() }()
	var vus []string
	for range 20 {
		time.Sleep(500 * time.Millisecond)
		if err := l.lireCanal(CanalSecurite, func(e *Entree) { vus = append(vus, e.Ident+" "+e.Message) }); err != nil {
			t.Fatal(err)
		}
		for _, v := range vus {
			if strings.HasPrefix(v, "Security [4720] evenement=compte_cree compte="+compte) {
				return
			}
		}
	}
	t.Fatalf("compte créé pas vu : %q", vus)
}
