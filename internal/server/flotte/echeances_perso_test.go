// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"strings"
	"testing"
	"time"
)

// SPEC § 500 : rappel du jour choisi à 7 jours après la date.
func TestEcheanceARappeler(t *testing.T) {
	auj := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	for _, x := range []struct {
		date   string
		rappel int
		jours  int
		oui    bool
	}{{"2027-01-27", 30, 30, true}, {"2027-01-28", 30, 31, false}, {"2026-12-28", 7, 0, true}, {"2026-12-21", 7, -7, true},
		{"2026-12-20", 7, -8, false}, {"2026-12-28", -1, 0, false}, {"n'importe", 30, 0, false}} {
		n, ok := EcheancePerso{Date: x.date, Rappel: x.rappel}.ARappeler(auj)
		if ok != x.oui || ok && n != x.jours {
			t.Errorf("%+v : %d %v", x, n, ok)
		}
	}
}

func TestEcheanceValider(t *testing.T) {
	auj := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	bonne := EcheancePerso{Nom: "  Contrat   fibre ", Genre: "contrat", Date: "2027-03-01", Rappel: 30}
	if err := bonne.valider(auj); err != nil || bonne.Nom != "Contrat fibre" {
		t.Fatalf("%v %q", err, bonne.Nom)
	}
	for nom, f := range map[string]func(*EcheancePerso){
		"sans nom":    func(e *EcheancePerso) { e.Nom = " " },
		"nom long":    func(e *EcheancePerso) { e.Nom = strings.Repeat("é", EcheancePersoNomMax+1) },
		"contrôle":    func(e *EcheancePerso) { e.Note = "a\x1bb" },
		"genre":       func(e *EcheancePerso) { e.Genre = "certificat" },
		"rappel":      func(e *EcheancePerso) { e.Rappel = 0 },
		"date":        func(e *EcheancePerso) { e.Date = "2027-02-30" },
		"trop vieux":  func(e *EcheancePerso) { e.Date = "2020-01-01" },
		"trop loin":   func(e *EcheancePerso) { e.Date = "2099-01-01" },
		"note longue": func(e *EcheancePerso) { e.Note = strings.Repeat("a", EcheancePersoNoteMax+1) },
	} {
		e := bonne
		if f(&e); e.valider(auj) == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
}
