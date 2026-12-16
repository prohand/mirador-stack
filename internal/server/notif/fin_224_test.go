// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Message de début et de fin plus riche (SPEC § 224.15) : « déjà vue N
// fois ces 7 derniers jours » et, à la fin, le pic d'une règle « au-dessus
// d'un seuil ».
func TestFinEnrichie(t *testing.T) {
	b := nouveauBanc(t)
	// Deux passages en alerte cette semaine, un il y a 10 jours (compté hors).
	for _, il := range []time.Duration{48 * time.Hour, 24 * time.Hour, 240 * time.Hour} {
		ms := b.horloge.Add(-il).UnixMilli()
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('CpuEleve', ?, 'critical', 'resolue', ?, ?, ?)`,
			`{"alertname":"CpuEleve","instance":"web","severity":"critical"}`, ms, ms, ms+60000); err != nil {
			t.Fatal(err)
		}
	}
	a := alerte(99, "CpuEleve", alertes.Critique, "web", b.horloge)
	a.AuDessus, a.ValeurDebut, a.ValeurMax = true, 91, 97.5
	b.debut(a)
	var texte string
	for _, m := range b.avancer(time.Minute) {
		texte += Texte(m, Mise{})
	}
	if !strings.Contains(texte, "🔂 Déjà vue 2 fois ces 7 derniers jours") {
		t.Errorf("début :\n%s", texte)
	}
	b.fin(a)
	texte = ""
	for _, m := range b.avancer(10 * time.Minute) {
		texte += Texte(m, Mise{})
	}
	for _, attendu := range []string{"· pic 97.5", "🔂 Déjà vue 2 fois"} {
		if !strings.Contains(texte, attendu) {
			t.Errorf("fin : %q absent :\n%s", attendu, texte)
		}
	}
	// Règle « en dessous d'un seuil » : pas de pic (le max n'y dit rien).
	a.AuDessus = false
	if s := Texte(&Message{Le: b.horloge, Type: TypeResolution, Resolues: []alertes.Alerte{a}}, Mise{}); strings.Contains(s, "pic") {
		t.Errorf("pic sur une règle en dessous :\n%s", s)
	}
}
