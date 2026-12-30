// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"strings"
	"testing"
	"time"
)

func TestIncidentValider(t *testing.T) {
	t0 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	h := t0.Add(-time.Hour).Unix()
	bons := []Incident{
		{Cause: IncidentErreur, Le: h, Repris: h + 10, Detail: "panic: x (a/b.c)", Version: "0.56.0"},
		{Cause: IncidentMachine, Le: t0.Add(-60 * 24 * time.Hour).Unix(), Repris: h}, // éteinte deux mois
		{Cause: IncidentInconnu, Le: h, Repris: h},
		{Cause: IncidentTache, Le: h, Tache: "SNMP : été"},
	}
	for _, i := range bons {
		if err := i.Valider(t0); err != nil {
			t.Errorf("%+v : %v", i, err)
		}
	}
	mauvais := []Incident{
		{},
		{Cause: "rm", Le: h, Repris: h},
		{Cause: IncidentErreur, Le: h},
		{Cause: IncidentErreur, Le: h, Repris: h - 1},
		{Cause: IncidentErreur, Le: h, Repris: h, Tache: "x"},
		{Cause: IncidentErreur, Le: 1, Repris: h},
		{Cause: IncidentErreur, Le: h, Repris: t0.Add(time.Hour).Unix()},
		{Cause: IncidentTache, Le: h},
		{Cause: IncidentTache, Le: h, Repris: h, Tache: "x"},
		{Cause: IncidentTache, Le: t0.Add(-31 * 24 * time.Hour).Unix(), Tache: "x"},
		{Cause: IncidentTache, Le: t0.Add(time.Hour).Unix(), Tache: "x"},
		{Cause: IncidentTache, Le: h, Tache: "a\nb"},
		{Cause: IncidentTache, Le: h, Tache: strings.Repeat("a", 121)},
		{Cause: IncidentTache, Le: h, Tache: "x", Detail: strings.Repeat("a", 301)},
		{Cause: IncidentTache, Le: h, Tache: "x", Detail: "\xff"},
		{Cause: IncidentTache, Le: h, Tache: "x", Version: "\x1b[31m"},
	}
	for _, i := range mauvais {
		if i.Valider(t0) == nil {
			t.Errorf("accepté : %+v", i)
		}
	}
}
