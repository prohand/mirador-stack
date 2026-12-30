// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Erreurs de l'agent (SPEC § 559) : reçues, notées une fois, validées,
// comptées sur une heure, bornées, oubliées avec la machine.
func TestIncidentsAgent(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id := idMachine(t, b, "pc")
	envoyer := func(l ...protocole.Incident) int {
		corps, _ := json.Marshal(protocole.Marche{Incidents: l})
		return b.requete(http.MethodPost, protocole.CheminMarche, token, corps, "").Code
	}
	arret := func(d time.Duration, cause string) protocole.Incident {
		return protocole.Incident{Cause: cause, Le: t0.Add(-d).Unix(), Repris: t0.Add(-d + 10*time.Second).Unix(), Detail: "panic: x", Version: "0.56.0"}
	}
	a := arret(5*time.Minute, protocole.IncidentErreur)
	tache := protocole.Incident{Cause: protocole.IncidentTache, Le: t0.Add(-time.Minute).Unix(), Tache: "UniFi", Detail: "index out of range"}
	for range 2 { // redit au démarrage suivant : pas de doublon
		if code := envoyer(a, tache); code != http.StatusNoContent {
			t.Fatalf("HTTP %d", code)
		}
	}
	l, err := ListerIncidents(ctx, b.db, id, t0.Add(-24*time.Hour), 10)
	if err != nil || len(l) != 2 || l[0] != tache || l[1] != a {
		t.Fatalf("notés : %+v %v", l, err)
	}
	envoyer(arret(10*time.Minute, protocole.IncidentInconnu), arret(20*time.Minute, protocole.IncidentMachine), arret(2*time.Hour, protocole.IncidentErreur))
	if n, err := ArretsRecents(ctx, b.db, t0.Add(-time.Hour)); err != nil || n[id] != 2 {
		t.Errorf("arrêts en une heure : %v %v (coupure de la machine et tâche à part)", n, err)
	}
	// Refusés.
	if envoyer() != http.StatusBadRequest || envoyer(a, protocole.Incident{Cause: "rm"}) != http.StatusBadRequest ||
		envoyer(make([]protocole.Incident, protocole.MaxIncidents+1)...) != http.StatusBadRequest {
		t.Error("message invalide accepté")
	}
	if w := b.requete(http.MethodPost, protocole.CheminMarche, "faux", []byte(`{}`), ""); w.Code != http.StatusUnauthorized {
		t.Errorf("sans jeton : %d", w.Code)
	}
	// 100 par machine, 30 jours.
	for i := range 130 {
		if _, err := NoterIncidents(ctx, b.db, id, []protocole.Incident{arret(time.Duration(i)*time.Hour, protocole.IncidentErreur)}, t0); err != nil {
			t.Fatal(err)
		}
	}
	if l, _ = ListerIncidents(ctx, b.db, id, time.Unix(0, 0), 1000); len(l) != incidentsParMachine {
		t.Errorf("%d gardés", len(l))
	}
	plus := t0.Add(60 * 24 * time.Hour)
	neuf := tache
	neuf.Le = plus.Unix()
	if _, err := NoterIncidents(ctx, b.db, id, []protocole.Incident{neuf}, plus); err != nil {
		t.Fatal(err)
	}
	if l, _ = ListerIncidents(ctx, b.db, id, time.Unix(0, 0), 1000); len(l) != 1 {
		t.Errorf("après 60 jours : %d", len(l))
	}
}
