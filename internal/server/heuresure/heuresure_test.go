// SPDX-License-Identifier: GPL-3.0-or-later

package heuresure

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

// banc : une machine dont on règle l'heure et le temps qui passe.
type banc struct {
	t    time.Time
	mono time.Duration
	s    *Suivi
}

func installer(arret time.Duration) *banc {
	b := &banc{t: time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)}
	b.s = nouveau(b.t.Add(-arret), slog.New(slog.NewTextHandler(io.Discard, nil)),
		func() time.Time { return b.t }, func() time.Duration { return b.mono })
	return b
}

func (b *banc) passe(d time.Duration) { b.t, b.mono = b.t.Add(d), b.mono+d }

// pendant : d passe, par pas de 30 s ; chaque machine envoie son heure (écart
// avec l'heure du serveur).
func (b *banc) pendant(d time.Duration, ecarts ...time.Duration) {
	for ; d > 0; d -= 30 * time.Second {
		b.passe(30 * time.Second)
		for i, e := range ecarts {
			b.s.Noter(int64(i+1), b.t.Add(e))
		}
	}
}

func (b *banc) verifier(t *testing.T, quoi string, ecart time.Duration, douteuse, indecise, purge bool) {
	t.Helper()
	if g := b.t.Sub(b.s.Maintenant()); (g - ecart).Abs() > time.Second {
		t.Errorf("%s : heure à %s de celle de la machine, attendu %s", quoi, g, ecart)
	}
	if e := b.s.Etat(); e.Douteuse != douteuse {
		t.Errorf("%s : douteuse %v", quoi, e.Douteuse)
	}
	if b.s.Indecise() != indecise || b.s.PurgePermise() != purge {
		t.Errorf("%s : indécise %v, purge %v", quoi, b.s.Indecise(), b.s.PurgePermise())
	}
}

const jour = 24 * time.Hour

// L'heure part 30 jours en avant puis revient : elle n'est jamais suivie.
func TestBondPuisRetour(t *testing.T) {
	b := installer(time.Minute)
	b.pendant(time.Hour, 0, 0, 0)
	b.verifier(t, "marche normale", 0, false, false, true)
	b.t = b.t.Add(30 * jour)
	b.verifier(t, "bond", 30*jour, true, true, false)
	// Trois machines à l'heure, et l'agent posé sur le serveur (même horloge fausse).
	b.pendant(5*time.Hour, -30*jour, -30*jour, -30*jour, 0)
	b.verifier(t, "5 h plus tard", 30*jour, true, false, false)
	b.t = b.t.Add(-30 * jour)
	b.verifier(t, "retour", 0, false, false, true)
}

// Petit écart, heure reculée puis remise : rien à signaler.
func TestPetitsEcarts(t *testing.T) {
	b := installer(time.Minute)
	for range 10 {
		b.t = b.t.Add(50 * time.Minute)
		b.verifier(t, "50 min", 0, false, false, true)
	}
	b.t = b.t.Add(-9 * jour)
	b.verifier(t, "recul", 0, false, false, true)
	b.pendant(time.Hour, 9*jour)
	b.t = b.t.Add(9 * jour)
	if b.verifier(t, "remise à l'heure", 0, false, false, false); b.s.avant != nil {
		t.Error("l'heure d'avant le recul sert deux fois")
	}
}

// Serveur mis en pause trois jours : deux machines confirment en une minute.
// Rien n'est effacé pour son âge avant un jour.
func TestPauseConfirmeeParLeParc(t *testing.T) {
	b := installer(time.Minute)
	b.passe(time.Hour)
	b.t = b.t.Add(3 * jour)
	b.verifier(t, "reprise", 3*jour, true, true, false)
	b.pendant(90*time.Second, 0, 0)
	b.verifier(t, "confirmée", 0, false, false, false)
	b.passe(23 * time.Hour)
	b.verifier(t, "23 h après", 0, false, false, false)
	b.passe(2 * time.Hour)
	b.verifier(t, "25 h après", 0, false, false, true)
}

// Personne pour confirmer : 30 minutes en marche, 2 au démarrage.
func TestPersonnePourConfirmer(t *testing.T) {
	b := installer(time.Minute)
	b.t = b.t.Add(3 * jour)
	b.verifier(t, "bond", 3*jour, true, true, false)
	b.pendant(29*time.Minute, 0)
	b.verifier(t, "29 min", 3*jour, true, true, false)
	b.pendant(2*time.Minute, 0)
	b.verifier(t, "31 min", 0, false, false, false)

	b = installer(5 * jour)
	b.verifier(t, "démarrage après 5 jours", 5*jour, true, true, false)
	b.pendant(150*time.Second, 0)
	b.verifier(t, "2 min 30 après", 0, false, false, false)

	b = installer(20 * time.Hour)
	b.verifier(t, "démarrage après 20 h", 0, false, false, true)
}

// Une machine à la mauvaise heure ne suffit pas à tromper le serveur, et une
// machine qui ne parle plus ne compte plus.
func TestAvis(t *testing.T) {
	b := installer(time.Minute)
	b.t = b.t.Add(3 * jour)
	b.pendant(time.Hour, 0, -3*jour)
	b.verifier(t, "une pour, une contre", 3*jour, true, false, false)
	b.pendant(3*time.Minute, 0)
	b.verifier(t, "la seconde s'est tue", 0, false, false, false)
}
