// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/logs"
	"mirador-stack/internal/collecteur/syslog"
)

// Revue du 16/12, SPEC § 230.3 : à l'arrêt, l'écoute est attendue avant
// la vidange finale ; la ligne qu'une connexion finit de lire pendant
// l'arrêt part dans le dernier lot (avant : perdue).
func TestSyslogArretAttendEcoute(t *testing.T) {
	muet := slog.New(slog.NewTextHandler(io.Discard, nil))
	masque, err := logs.NewMasqueur(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	serveur, err := syslog.Nouveau(syslog.Options{Ecoute: "192.168.1.10:6514"})
	if err != nil {
		t.Fatal(err)
	}
	file := envoi.NewFile(1 << 20)
	s := &Syslog{journal: muet, canal: make(chan syslog.Ligne, 10), masque: masque, serveur: serveur,
		lot: logs.NewLot("", "syslog", "", "", 1<<20), file: file,
		exp: envoi.NewExpediteur(file, envoi.Options{URL: "http://192.0.2.10/insert", Journal: muet})}
	s.ecouter = func(ctx context.Context) error {
		<-ctx.Done()
		time.Sleep(100 * time.Millisecond) // une connexion finit sa ligne
		s.canal <- syslog.Ligne{Hote: "nas", App: "app", Niveau: "info", Texte: "dernière ligne", Heure: time.Now()}
		return nil
	}
	ctx, arreter := context.WithCancel(context.Background())
	ctxEnvoi, arreterEnvoi := context.WithCancel(context.Background())
	arreterEnvoi() // pas d'envoi : le lot reste dans la file
	fini := make(chan struct{})
	go func() { s.Tourner(ctx, ctxEnvoi); close(fini) }()
	time.Sleep(20 * time.Millisecond)
	arreter()
	select {
	case <-fini:
	case <-time.After(10 * time.Second):
		t.Fatal("Tourner ne s'arrête pas")
	}
	if lots, _, _ := file.Etat(); lots != 1 {
		t.Fatalf("%d lot(s) en file après l'arrêt : la dernière ligne est perdue", lots)
	}
}
