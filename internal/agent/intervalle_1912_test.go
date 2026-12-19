// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"testing"
	"time"
)

// Revue du 19/12, SPEC § 245 : un ancien réglage plus lent que 1 min est
// ramené à 1 min ; l'agent annonce son rythme (règle AgentMuet).
func TestIntervalleAnnonceEtBorne(t *testing.T) {
	for _, c := range []struct{ regle, veut time.Duration }{
		{30 * time.Second, 30 * time.Second},
		{time.Minute, time.Minute},
		{5 * time.Minute, time.Minute},
	} {
		cfg := cfgTest("http://127.0.0.1:1/")
		cfg.Intervalle, cfg.IntervalleLent = c.regle, 10*time.Minute
		a := Nouveau(cfg, "x", journalMuet())
		if a.cfg.Intervalle != c.veut {
			t.Errorf("%v : rythme %v", c.regle, a.cfg.Intervalle)
		}
		a.Remplir(time.Now(), false)
		vu := false
		for _, s := range a.lot.Samples {
			if s.Name == "mirador_agent_intervalle_secondes" {
				vu = s.Value == c.veut.Seconds()
			}
		}
		if !vu {
			t.Errorf("%v : rythme annoncé absent ou faux", c.regle)
		}
	}
}
