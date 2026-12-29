// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// SPEC § 523 : le prochain tour tombe à la fin de l'attente du groupe, sans
// tourner à vide quand un message est retenu ou déjà parti.
func TestAvantEnvoi(t *testing.T) {
	b := nouveauBanc(t)
	if d := b.g.avantEnvoi(); d != rythmeTour {
		t.Fatalf("rien à dire : %v", d)
	}
	b.debut(alerte(1, "AgentMuet", alertes.Critique, "pc1", b.horloge)) // 10 s d'attente
	if d := b.g.avantEnvoi(); d != rythmeTour {
		t.Errorf("au début : %v", d)
	}
	b.horloge = b.horloge.Add(8 * time.Second)
	if d := b.g.avantEnvoi(); d != 2*time.Second {
		t.Errorf("2 s avant la fin de l'attente : %v", d)
	}
	b.horloge = b.horloge.Add(3 * time.Second) // retenue pour une autre raison
	if d := b.g.avantEnvoi(); d != rythmeTour {
		t.Errorf("attente dépassée : %v", d)
	}
	if m := b.avancer(0); len(m) != 1 {
		t.Fatalf("%d message(s)", len(m))
	}
	if d := b.g.avantEnvoi(); d != rythmeTour {
		t.Errorf("message parti : %v", d)
	}
}

// La boucle part à la fin de l'attente, sans attendre son tour de 5 s. (Temps
// réel : la base ouverte ailleurs empêche le temps simulé.)
func TestBoucleALHeure(t *testing.T) {
	b := nouveauBanc(t)
	b.g.opt.Maintenant = time.Now
	r := ReglagesDefaut()
	r.Mode, r.Canaux.Telegram = Actif, &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
	route := r.Routes[alertes.Critique]
	route.Attente = alertes.Duree(time.Second)
	r.Routes[alertes.Critique] = route
	if err := EcrireReglages(t.Context(), b.db, r, cleTest, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	b.g.Tour(t.Context()) // réglages relus
	ctx, fin := context.WithCancel(t.Context())
	fini := make(chan struct{})
	go func() { b.g.Boucle(ctx); close(fini) }()
	defer func() { fin(); <-fini }()
	debut := time.Now()
	b.debut(alerte(1, "AgentMuet", alertes.Critique, "pc1", debut))
	for time.Since(debut) < 4*time.Second {
		if m := b.env.vider(); len(m) == 1 {
			if d := time.Since(debut); d < time.Second {
				t.Errorf("parti trop tôt : %v", d)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("message pas parti à la fin de l'attente")
}
