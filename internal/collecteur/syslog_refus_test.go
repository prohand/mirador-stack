// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"testing"
	"time"

	"mirador-stack/internal/agent/envoi"
)

// Syslog désactivé (nil) ou sans écoute : PartagerRefus et AttendreFinEnvoi
// ne font rien et ne bloquent pas l'arrêt du collecteur (revue du 29/11).
func TestSyslogRefusEtAttenteSansEcoute(t *testing.T) {
	var s *Syslog
	s.PartagerRefus(&envoi.Refus{})
	if !s.AttendreFinEnvoi(time.Millisecond) {
		t.Fatal("syslog nil : attente en échec")
	}
	vide := &Syslog{}
	vide.PartagerRefus(&envoi.Refus{})
	debut := time.Now()
	if !vide.AttendreFinEnvoi(time.Second) || time.Since(debut) > 100*time.Millisecond {
		t.Fatal("syslog sans écoute : attente inutile")
	}
}
