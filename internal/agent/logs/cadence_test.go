// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"net/http"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// SPEC § 469 : 10 s seulement si le serveur le dit, et jamais pour une erreur.
func TestCadence(t *testing.T) {
	var c Cadence
	if c.Attente(false) != AttenteCourte {
		t.Error("sans réponse : rythme court")
	}
	for v, voulu := range map[string]time.Duration{"10": 10 * time.Second, "": AttenteCourte, "0": AttenteCourte, "-5": AttenteCourte,
		"5": 5 * time.Second, "99999999999": AttenteLongue, "3600": AttenteLongue, "x": AttenteCourte} {
		h := http.Header{}
		if v != "" {
			h.Set(protocole.EnteteLogsAttente, v)
		}
		c.Reponse(h)
		if d := c.Attente(false); d != voulu {
			t.Errorf("%q : %s, attendu %s", v, d, voulu)
		}
		if c.Attente(true) != AttenteCourte {
			t.Errorf("%q : une erreur attend", v)
		}
	}
}

func TestLotUrgent(t *testing.T) {
	l := NewLot("pc", "journal", "", "", 1<<20)
	l.Ajouter(time.Now(), "bonjour", Champs{{"unit", "x"}, {"level", "info"}})
	if l.Urgent() {
		t.Error("info urgente")
	}
	l.Ajouter(time.Now(), "disque mort", Champs{{"unit", "x"}, {"level", "err"}})
	if !l.Urgent() {
		t.Error("erreur pas urgente")
	}
	if l.Vider(); l.Urgent() {
		t.Error("lot vidé encore urgent")
	}
	if l.Presser(); l.Urgent() {
		t.Error("lot vide urgent")
	}
}
