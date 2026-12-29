// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"errors"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/collect"
	mm "mirador-stack/internal/agent/metrics"
)

type collecteurFaux struct {
	nom string
	err error
}

func (c collecteurFaux) Nom() string               { return c.nom }
func (c collecteurFaux) Lent() bool                { return false }
func (c collecteurFaux) Collecter(*mm.Batch) error { return c.err }

// SPEC § 523 : durée et erreurs d'un collecteur envoyées seulement s'il est
// lent ou s'il a raté.
func TestMesuresInternesUtiles(t *testing.T) {
	a := NouveauAvec(cfgTest("http://127.0.0.1:1"), "jeton-de-test-0123456789", journalMuet(), Options{Collecteurs: []collect.Collecteur{collecteurFaux{"bien", nil}, collecteurFaux{"rate", errors.New("x")}}})
	a.Cycle(time.Now(), true)
	noms := func() (l []string) {
		for _, s := range a.lot.Samples {
			if strings.HasPrefix(s.Name, "mirador_agent_collect_") {
				l = append(l, strings.TrimPrefix(s.Name, "mirador_agent_collect_")+"/"+s.Labels[0].Value)
			}
		}
		return l
	}
	if l := noms(); len(l) != 1 || l[0] != "errors_total/rate" {
		t.Errorf("envoyées : %v", l)
	}
	a.duree["bien"] = 700 * time.Millisecond
	a.lot.Reset(1)
	a.ajouterInternes()
	if l := noms(); len(l) != 2 || l[0] != "duration_seconds/bien" {
		t.Errorf("collecte lente : %v", l)
	}
}
