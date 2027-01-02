// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Retour du 04/12 : tableau Proxmox VE, filtre « Nœud » sur « tous » : les
// courbes des métriques node_* montraient toutes les machines du parc. Le
// « tous » d'un filtre de machines se limite maintenant à sa liste.
func TestTousFiltreMachines(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "mirador_pve_invite_info", "instance", "pve1", "id", "100", "nom", "vm"}, constante(1)},
		{[]string{"__name__", "mirador_pve_invite_en_marche", "instance", "pve1", "id", "100", "type", "qemu"}, constante(1)},
		{[]string{"__name__", "node_load1", "instance", "pve1"}, constante(1)},
		{[]string{"__name__", "node_load1", "instance", "web.exemple+1"}, constante(2)},
		{[]string{"__name__", "node_load1", "instance", "nas"}, constante(3)},
		// Piège : correspondrait si le point n'était pas échappé.
		{[]string{"__name__", "node_load1", "instance", "webXexemple+1"}, constante(4)},
	})
	tb, _ := b.c.tableauOuCatalogue("proxmox")
	if tb == nil {
		t.Fatal("tableau proxmox absent")
	}
	ctx := context.Background()
	m := b.h.maintenant()
	vals := map[string]string{"node": ""}
	b.c.completerTous(ctx, tb, vals, m, nil)
	expr := substituer(`node_load1{instance=~"$node"}`, vals, time.Minute, time.Hour)
	if expr != `node_load1{instance=~"pve1"}` {
		t.Fatalf("expression : %s", expr)
	}
	c := b.c.courbe(ctx, []Requete{{ID: "A", Expr: `node_load1{instance=~"$node"}`, Legende: "{{instance}}"}}, "", vals, time.Hour, m)
	if len(c.Series) != 1 || c.Series[0].Nom != "pve1" {
		t.Errorf("courbe : %+v (pve1 seul attendu)", c.Series)
	}
	// Exclusion (!~) : toujours « rien n'est exclu ».
	if e := substituer(`x{instance!~"$node"}`, vals, time.Minute, time.Hour); e != `x{instance!~"a^"}` {
		t.Errorf("exclusion : %s", e)
	}
	// Valeur choisie : égalité exacte, comme avant.
	if e := substituer(`x{instance=~"$node"}`, map[string]string{"node": "pve1", cleTous("node"): "pve1|pve2"}, time.Minute, time.Hour); e != `x{instance="pve1"}` {
		t.Errorf("valeur choisie : %s", e)
	}
	// Points et « + » échappés, expression valide et exacte.
	alt := alternance([]string{"web.exemple+1", "nas"})
	e := substituer(`node_load1{instance=~"$n"}`, map[string]string{"n": "", cleTous("n"): alt}, time.Minute, time.Hour)
	if _, err := alertes.AnalyserExpr(e); err != nil {
		t.Fatalf("%s : %v", e, err)
	}
	ech, err := b.c.instant(ctx, e, m)
	if err != nil || len(ech) != 2 {
		t.Errorf("alternance échappée (point et + littéraux) : %s → %v %v", e, ech, err)
	}
	// Liste vide : aucune machine.
	if e := substituer(`x{instance=~"$n"}`, map[string]string{"n": "", cleTous("n"): ""}, time.Minute, time.Hour); e != `x{instance=~"a^"}` {
		t.Errorf("liste vide : %s", e)
	}
	// Filtre qui ne porte pas sur instance (site, interface…) : inchangé.
	if tl, _ := b.c.tableauOuCatalogue("serveurs-linux"); tl != nil {
		v := map[string]string{"site": "", "env": "", "instance": ""}
		b.c.completerTous(ctx, tl, v, m, nil)
		if _, ok := v[cleTous("site")]; ok {
			t.Error("filtre « site » ne doit pas être complété")
		}
	}
	// La clé interne n'apparaît jamais dans les adresses des courbes.
	rs := b.c.evaluerTableau(ctx, tb, vals, "6h", 6*time.Hour, m, nil)
	for _, r := range rs {
		for _, p := range r.Panneaux {
			if strings.Contains(p.Courbe, "tous") || strings.Contains(p.Courbe, "%00") {
				t.Fatalf("clé interne dans l'adresse : %s", p.Courbe)
			}
		}
	}
}
