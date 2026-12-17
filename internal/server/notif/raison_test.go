// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Raison précise jointe au message (SPEC § 224.9) : sonde en échec, « délai
// dépassé » au lieu de « voir la page Sondes ».
func TestRaisonDansLeMessage(t *testing.T) {
	b := nouveauBanc(t)
	b.g.opt.Raison = func(_ context.Context, a *alertes.Alerte) string {
		if a.Regle == "SondeEnEchec" {
			return "délai dépassé\n(10 s)" // retour à la ligne nettoyé
		}
		return ""
	}
	b.debut(alerte(1, "SondeEnEchec", alertes.Critique, "collecteur", b.horloge))
	b.debut(alerte(2, "DisqueQuasiPlein", alertes.Critique, "nas", b.horloge))
	ms := b.avancer(15 * time.Second)
	if len(ms) == 0 {
		t.Fatal("aucun message")
	}
	var texte string
	for _, m := range ms {
		texte += Texte(m, Mise{})
	}
	if !strings.Contains(texte, "🔎 Raison : délai dépassé (10 s)") {
		t.Errorf("raison absente :\n%s", texte)
	}
	if strings.Count(texte, "🔎") != 1 {
		t.Errorf("raison sur une alerte qui n'en a pas :\n%s", texte)
	}
}

// Règle oui/non (SPEC § 224.10) : pas de « valeur 0 » dans le message.
func TestMessageSansValeur(t *testing.T) {
	b := nouveauBanc(t)
	a := alerte(1, "MachineEteinte", alertes.Critique, "nas", b.horloge)
	a.SansValeur = true
	b.debut(a)
	b.debut(alerte(2, "DisqueQuasiPlein", alertes.Critique, "web", b.horloge))
	var texte string
	for _, m := range b.avancer(15 * time.Second) {
		texte += Texte(m, Mise{})
	}
	if strings.Count(texte, "valeur ") != 1 {
		t.Errorf("valeur écrite pour la règle oui/non, ou absente pour l'autre :\n%s", texte)
	}
}
