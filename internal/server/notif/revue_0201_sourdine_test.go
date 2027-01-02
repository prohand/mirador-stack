// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Des alertes qui se taisent l'une l'autre : aucun message ne partait.
func TestAlertesQuiSeTaisent(t *testing.T) {
	now := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC)
	al := func(regle, grav, inst string) alertes.Alerte {
		return alertes.Alerte{Regle: regle, Gravite: grav, Etat: alertes.Active, ActiveLe: now.Add(-time.Hour),
			Etiquettes: labels.FromStrings("alertname", regle, "severity", grav, "instance", inst)}
	}
	dep := func(enfant, parent string) Dependance {
		c, err := LireCible(enfant)
		if err != nil {
			t.Fatal(err)
		}
		return Dependance{Parent: parent, enfant: c}
	}
	inhiber := func(source, cible string) Inhibition {
		s, err1 := LireSelecteur(source)
		c, err2 := LireSelecteur(cible)
		if err1 != nil || err2 != nil {
			t.Fatal(err1, err2)
		}
		return Inhibition{fsource: s, fcible: c, Egales: []string{"instance"}}
	}
	pannes := func(noms ...string) (out []alertes.Alerte) {
		for _, n := range noms {
			out = append(out, al("AgentMuet", "critical", n))
		}
		return out
	}
	groupes := map[string]string{"sw1": "reseau", "sw2": "reseau", "sw3": "reseau"}
	for _, c := range []struct {
		nom     string
		deps    []Dependance
		inh     []Inhibition
		actives []alertes.Alerte
		parlent string // machine/règle des alertes envoyées
	}{
		{"l'une dépend de l'autre", []Dependance{dep("machine:a", "b"), dep("machine:b", "a"), dep("machine:c", "a")}, nil,
			pannes("a", "b", "c"), "a/AgentMuet b/AgentMuet"},
		{"groupe qui dépend de deux de ses membres", []Dependance{dep("groupe:reseau", "sw1"), dep("groupe:reseau", "sw2")}, nil,
			pannes("sw1", "sw2", "sw3"), "sw1/AgentMuet sw2/AgentMuet"},
		{"en cercle de trois", []Dependance{dep("machine:a", "b"), dep("machine:b", "c"), dep("machine:c", "a")}, nil,
			pannes("a", "b", "c"), "a/AgentMuet b/AgentMuet c/AgentMuet"},
		{"boucle coupée : un seul des deux est en panne", []Dependance{dep("machine:a", "b"), dep("machine:b", "a")}, nil,
			append(pannes("a"), al("DisquePlein", "warning", "b")), "a/AgentMuet"},
		{"en chaîne : seule la première parle, comme avant", []Dependance{dep("machine:a", "b"), dep("machine:b", "c")}, nil,
			pannes("a", "b", "c"), "c/AgentMuet"},
		// a ne dépend que de b, qu'elle fait taire : dans le doute, elle part.
		{"cercle derrière une vraie cause", []Dependance{dep("machine:a", "b"), dep("machine:b", "a"), dep("machine:b", "box")}, nil,
			pannes("a", "b", "box"), "a/AgentMuet box/AgentMuet"},
		{"inhibition dont la source est aussi la cible", nil, []Inhibition{inhiber(`{severity="critical"}`, `{severity=~"critical|warning"}`)},
			[]alertes.Alerte{al("DisquePlein", "critical", "nas"), al("RaidDegrade", "critical", "nas"), al("CpuEleve", "warning", "nas")}, "nas/DisquePlein nas/RaidDegrade"},
		{"source qui n'est pas la cible", nil, []Inhibition{inhiber(`{alertname=~"AgentMuet|RaidDegrade"}`, `{alertname=~"RaidDegrade|CpuEleve"}`)},
			[]alertes.Alerte{al("RaidDegrade", "critical", "nas"), al("AgentMuet", "critical", "nas"), al("CpuEleve", "warning", "nas")}, "nas/AgentMuet"},
		{"une dépendance et une inhibition qui se croisent", []Dependance{dep("machine:a", "b")}, []Inhibition{{
			fsource: inhiber(`{instance="a"}`, `{instance="b"}`).fsource, fcible: inhiber(`{instance="a"}`, `{instance="b"}`).fcible}},
			pannes("a", "b"), "a/AgentMuet b/AgentMuet"},
	} {
		s := &Sourdine{groupes: groupes, siteMachine: map[string]string{}, reglesPanne: map[string]bool{"AgentMuet": true}, dependances: c.deps, inhibitions: c.inh}
		prep := s.Preparer(c.actives)
		var parlent []string
		for i := range c.actives {
			if a := &c.actives[i]; s.RaisonAvec(a, prep, now) == "" {
				parlent = append(parlent, a.Machine()+"/"+a.Regle)
			}
		}
		if x := strings.Join(parlent, " "); x != c.parlent {
			t.Errorf("%s : envoyées %q, attendu %q", c.nom, x, c.parlent)
		}
	}
}

// Pire cas : 2 000 alertes critiques qui se taisent toutes l'une l'autre.
func TestAlertesQuiSeTaisentGrandParc(t *testing.T) {
	now := time.Now()
	x, _ := LireSelecteur(`{severity="critical"}`)
	s := &Sourdine{inhibitions: []Inhibition{{fsource: x, fcible: x}}}
	var actives []alertes.Alerte
	for i := range 2000 {
		actives = append(actives, alerte(int64(i), "AgentMuet", alertes.Critique, fmt.Sprintf("m%04d", i), now))
	}
	debut, prep := time.Now(), s.Preparer(actives)
	for i := range actives {
		if r := s.RaisonAvec(&actives[i], prep, now); r != "" {
			t.Fatalf("alerte %d tue : %s", i, r)
		}
	}
	if d := time.Since(debut); d > 2*time.Second {
		t.Errorf("trop lent : %v", d)
	}
}

// Dépendance en boucle refusée à la saisie ; celle déjà en base ne bloque rien.
func TestDependanceEnBoucleRefusee(t *testing.T) {
	db, ctx, t0 := baseTest(t), t.Context(), time.Now()
	ajouter := func(enfant, parent string) (int64, error) {
		return AjouterDependance(ctx, db, enfant, parent, "test", "", t0)
	}
	for _, x := range [][2]string{{"machine:a", "b"}, {"machine:b", "c"}, {"groupe:reseau", "sw1"}, {"groupe:reseau", "sw2"}} {
		if _, err := ajouter(x[0], x[1]); err != nil {
			t.Fatal(x, err)
		}
	}
	for _, x := range [][2]string{{"machine:b", "a"}, {"machine:c", "a"}} {
		if _, err := ajouter(x[0], x[1]); err == nil || !strings.Contains(err.Error(), "en boucle") {
			t.Errorf("%v : %v", x, err)
		}
	}
	id, err := ajouter("machine:d", "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := ModifierDependance(ctx, db, id, "machine:c", "a", "test", "", t0); err == nil {
		t.Error("modification en boucle acceptée")
	}
	// Boucle écrite par une version d'avant.
	if _, err := db.Exec(`INSERT INTO dependances(id, enfant, parent, commentaire, cree_le) VALUES (900, 'machine:c', 'a', '', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := ModifierDependance(ctx, db, 900, "machine:c", "a", "test", "un commentaire", t0); err != nil {
		t.Errorf("commentaire d'une boucle déjà là : %v", err)
	}
	if _, err := ajouter("machine:e", "a"); err != nil {
		t.Errorf("dépendance à côté d'une boucle : %v", err)
	}
	if err := ModifierDependance(ctx, db, 900, "machine:c", "z", "test", "", t0); err != nil {
		t.Errorf("sortir de la boucle : %v", err)
	}
}
