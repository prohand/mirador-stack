// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"slices"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Revue du 16/12 (SPEC § 230) : une alerte retenue (sa cause est en panne)
// ne doit pas être marquée « annoncée » quand une autre alerte du même
// groupe part. Sinon elle n'est jamais envoyée.
const ctPostfix = "mailcowdockerized-postfix-mailcow-1"

func TestRetenueNonMarqueeAnnoncee(t *testing.T) {
	b := bancConteneurs(t, "mail/crowdsec -> sonde:LAPI CrowdSec\n", conteneursMail("crowdsec"), nil)
	t0 := b.horloge
	b.actives = append(b.actives, sondeKO(1, t0, alertes.EnAttente))
	b.debut(boucle(2, ctCrowdsec, t0)) // retenue : sa cause est en attente
	b.debut(boucle(3, ctPostfix, t0))  // même groupe, sans lien : part seule
	got := envoyees(b.avancer(time.Minute))
	if !slices.Equal(got, []string{"DockerConteneurEnBoucle/" + ctPostfix}) {
		t.Fatalf("d'abord postfix seul : %v", got)
	}
	// La sonde reste en attente : le conteneur part après RetenueRacine.
	var tout []string
	for i := 0; i < 5; i++ {
		tout = append(tout, envoyees(b.avancer(time.Minute))...)
	}
	if !slices.Contains(tout, "DockerConteneurEnBoucle/"+ctCrowdsec) {
		t.Fatalf("le conteneur retenu n'est jamais parti : %v", tout)
	}
}
