// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Fin d'une prise en charge en même temps qu'une nouvelle alerte du groupe :
// le même rappel partait deux fois, à quelques secondes.
func TestFinDePriseEnChargeUnSeulMessage(t *testing.T) {
	b, ctx := nouveauBanc(t), t.Context()
	a := alerte(5, "CpuEleve", alertes.Critique, "pc1", b.horloge)
	b.debut(a)
	if m := b.avancer(time.Minute); len(m) != 1 {
		t.Fatalf("premier envoi : %+v", m)
	}
	if _, err := b.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut) VALUES (5, 'CpuEleve', '{}', 'critical', 'active', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := Acquitter(ctx, b.db, 5, "moi", "je regarde", b.horloge.Add(30*time.Minute), b.horloge); err != nil {
		t.Fatal(err)
	}
	b.avancer(20 * time.Minute)
	b.debut(alerte(6, "CpuEleve", alertes.Critique, "pc1", b.horloge, "coeur", "2"))
	m := b.avancer(11 * time.Minute)
	if len(m) != 1 || len(m[0].Actives) != 2 {
		t.Fatalf("nouvelle alerte et rappel ensemble : %+v", m)
	}
	for range 6 {
		if m := b.avancer(5 * time.Second); len(m) != 0 {
			t.Fatalf("rappel envoyé une seconde fois : %+v", m[0])
		}
	}
}

// Mail d'un message de Mirador lui-même : le sujet était « [Mirador] » seul.
func TestSujetMailMessageDeMirador(t *testing.T) {
	m := &Message{Type: "securite", Systeme: "⚠️ Compte verrouillé\nAdresse : 192.0.2.1"}
	if s := sujetMail(m, i18n.FR); s != "[Mirador] ⚠️ Compte verrouillé" {
		t.Errorf("sujet %q", s)
	}
	m.Systeme = strings.Repeat("é", 500)
	if s := sujetMail(m, i18n.FR); len([]rune(s)) > 131 || !strings.HasSuffix(s, "…") {
		t.Errorf("sujet trop long : %q", s)
	}
}
