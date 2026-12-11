// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
)

// fausseHabitude : 10 à 20 % pour web1, mesure « CPU » seulement.
type fausseHabitude struct{ demandes []string }

func (f *fausseHabitude) Bande(instance, mesure string, x []int64) (bas, haut []*float64) {
	f.demandes = append(f.demandes, instance+"|"+mesure)
	if instance != "web1" || mesure != "CPU" {
		return nil, nil
	}
	b, h := 10.0, 20.0
	bas, haut = make([]*float64, len(x)), make([]*float64, len(x))
	for i := range x {
		bas[i], haut[i] = &b, &h
	}
	return bas, haut
}

// Zone grise « habituel » (SPEC § 190) : courbe CPU d'une seule machine ;
// pas sur plusieurs machines, ni sur une courbe sans habitude.
func TestHabitudeCourbe(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	idle := func(occupe float64) func(int) float64 {
		return func(k int) float64 { return float64(k) * 30 * (1 - occupe) }
	}
	b.metriquesSimulees(t, []serieTest{
		{etq: []string{"__name__", "node_cpu_seconds_total", "instance", "web1", "cpu", "0", "mode", "idle"}, f: idle(0.15)},
		{etq: []string{"__name__", "node_cpu_seconds_total", "instance", "web2", "cpu", "0", "mode", "idle"}, f: idle(0.5)},
		{etq: []string{"__name__", "node_load5", "instance", "web1"}, f: constante(0.3)},
		{etq: []string{"__name__", "node_uname_info", "instance", "web1", "site", "maison", "env", "prod"}, f: constante(1)},
		{etq: []string{"__name__", "node_uname_info", "instance", "web2", "site", "maison", "env", "prod"}, f: constante(1)},
		{etq: []string{"__name__", "node_cpu_seconds_total", "instance", "web1", "cpu", "0", "mode", "user"}, f: idle(0.85)},
	})
	f := &fausseHabitude{}
	b.c.opt.Habitudes = f
	c, _ := b.premierAdmin("admin", mdpAdmin)

	_, js, _ := b.get(c, "/data/chart?instance=web1&panneau=1.0&periode=6h&tableau=serveurs-linux&annoter=1")
	if !strings.Contains(js, `"habitude":{"bas":[10,10,`) || !strings.Contains(js, `"haut":[20,20,`) {
		t.Errorf("zone d'habitude absente : %.300s", js[max(0, strings.Index(js, `"habitude"`)):])
	}
	// Plusieurs machines (filtre « tous ») : pas de zone.
	_, js, _ = b.get(c, "/data/chart?panneau=1.0&periode=6h&tableau=serveurs-linux")
	if !strings.Contains(js, `"nom":"web2"`) || strings.Contains(js, `"habitude"`) {
		t.Errorf("zone d'habitude sur plusieurs machines : %.200s", js[max(0, strings.Index(js, `"series"`)):])
	}
	// Courbe sans habitude (charge) : la source n'est pas interrogée.
	f.demandes = nil
	_, js, _ = b.get(c, "/data/chart?instance=web1&panneau=1.1&periode=6h&tableau=serveurs-linux")
	if strings.Contains(js, `"habitude"`) || len(f.demandes) != 0 {
		t.Errorf("habitude sur la courbe de charge : %v", f.demandes)
	}
}
