// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"log/slog"
	"testing"
	"time"
)

// mirador redémarré pendant que la messagerie est muette : ses derniers
// chiffres restent, ses alertes aussi (SPEC § 468).
func TestChiffresApresRedemarrage(t *testing.T) {
	f, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai, Jours: 7})
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	if s.Etat().Chiffres() != nil {
		t.Error("jamais lu : rien ne doit être inventé")
	}
	if err := s.Tour(t.Context(), t0, true); err != nil {
		t.Fatal(err)
	}
	verifier := func(s *Suivi, quand string, boites int) {
		t.Helper()
		c := s.Etat().Chiffres()
		if c == nil || c.Differes != 1 || len(c.Boites) != boites || boites == 1 && c.Boites[0] != (BoitePleine{"alice@example.org", 96}) {
			t.Errorf("%s : %+v", quand, c)
		}
	}
	verifier(s, "lu", 1)
	redemarrer := func() *Suivi {
		n := &Suivi{ID: s.ID, DB: s.DB, Reglages: s.Reglages, Cle: s.Cle, Journal: slog.New(slog.DiscardHandler), HTTP: s.HTTP}
		if err := n.Ouvrir(t.Context()); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Seule la liste des boîtes manque au redémarrage.
	boites := f.reponses["mailbox/all"]
	delete(f.reponses, "mailbox/all")
	n := redemarrer()
	if err := n.Tour(t.Context(), t0.Add(time.Minute), true); err != nil {
		t.Fatal(err)
	}
	verifier(n, "boîtes illisibles", 1)

	// Serveur tout à fait muet.
	f.cle = "autre"
	n = redemarrer()
	if err := n.Tour(t.Context(), t0.Add(2*time.Minute), true); err == nil {
		t.Fatal("lecture réussie")
	}
	verifier(n, "muet", 1)

	// De retour, boîte vidée : l'alerte peut se fermer.
	f.cle, f.reponses["mailbox/all"] = cleEssai, `[{"username":"alice@example.org","active":1,"quota":1000,"quota_used":"10","messages":1}]`
	if err := n.Tour(t.Context(), t0.Add(10*time.Minute), true); err != nil {
		t.Fatal(err)
	}
	verifier(n, "vidée", 0)
	f.reponses["mailbox/all"] = boites
}
