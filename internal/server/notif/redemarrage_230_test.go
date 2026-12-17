// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Revue du 16/12 (SPEC § 230.2) : au redémarrage, une alerte en cours
// mais en sourdine (maintenance) n'a jamais été envoyée ; elle part à la
// fin de la maintenance. Une alerte hors sourdine n'est pas renvoyée.
func TestRedemarrageSourdine(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	t0 := b.horloge
	if _, err := AjouterMaintenance(ctx, b.db, "machine:pc1", t0, t0.Add(time.Hour), nil, "moi", "", t0); err != nil {
		t.Fatal(err)
	}
	b.actives = []alertes.Alerte{
		alerte(1, "CpuEleve", alertes.Avertissement, "pc1", t0.Add(-time.Hour)),
		alerte(2, "CpuEleve", alertes.Avertissement, "pc2", t0.Add(-time.Hour)),
	}
	g, err := Nouveau(ctx, Options{DB: b.db, Envoyeur: b.env,
		EnCours: func() []alertes.Alerte { return b.actives }, Maintenant: func() time.Time { return b.horloge }})
	if err != nil {
		t.Fatal(err)
	}
	b.g = g
	if m := b.avancer(time.Minute); len(m) != 0 {
		t.Fatalf("pendant la maintenance : %+v", m)
	}
	// Fin de la maintenance : pc1 part comme nouvelle alerte ; pc2, déjà
	// annoncée avant le redémarrage, ne revient pas comme nouvelle.
	var nouvelles []string
	for range 70 {
		for _, m := range b.avancer(time.Minute) {
			for _, a := range m.Actives[:m.Nouvelles] {
				nouvelles = append(nouvelles, a.Machine())
			}
		}
	}
	if len(nouvelles) != 1 || nouvelles[0] != "pc1" {
		t.Fatalf("nouvelles après la maintenance : %v, attendu [pc1]", nouvelles)
	}
}
