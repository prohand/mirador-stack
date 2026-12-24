// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
)

// Agents (SPEC § 336) : une machine régulière qui se tait est signalée ; une
// machine rarement visée, muette ou dont la lecture est coupée, non.
func TestSanteFluxAgents(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	fin := b.h.maintenant()
	agents := []flotte.InfoMachine{}
	for _, n := range []string{"actif", "arrete", "rare", "coupe", "sansregle"} {
		agents = append(agents, flotte.InfoMachine{Nom: n, VuLe: fin.Unix()})
	}
	if l := b.c.ligneFluxAgents(ctx, agents, fin); l.Etat != "eteint" {
		t.Errorf("sans magasin : %+v", l)
	}
	h := fin
	mag := func(nom string) *fluxbloques.Magasin {
		db, err := base.Ouvrir(filepath.Join(t.TempDir(), nom))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		m, err := fluxbloques.Nouveau(ctx, fluxbloques.Options{DB: db, Maintenant: func() time.Time { return h }})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	e, so := mag("e.db"), mag("s.db")
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, so)
	if l := b.c.ligneFluxAgents(ctx, agents, fin); l.Etat != "eteint" || len(l.Chiffres) != 0 {
		t.Errorf("rien reçu : %+v", l)
	}
	recevoir := func(ilYA time.Duration, n int, pfs ...string) {
		h = fin.Add(-ilYA)
		for _, pf := range pfs {
			e.Recevoir(pf, protocole.FluxBloque{Sens: "entrant", IP: netip.MustParseAddr("203.0.113.5"), Port: 22, Proto: "tcp", N: n}, h)
		}
		e.Ecrire(ctx, true)
	}
	recevoir(5*24*time.Hour, 1, "arrete", "coupe", "rare")
	recevoir(4*24*time.Hour, 1, "arrete", "coupe")
	recevoir(3*24*time.Hour, 1, "arrete", "coupe")
	recevoir(time.Hour, 12, "actif")
	h = fin
	b.c.opt.Flux.DefinirReglages(map[string]fluxbloques.Reglage{"coupe": {Lecture: fluxbloques.LectureNon}})
	b.metriquesSimulees(t, []serieTest{{[]string{"__name__", "node_firewall_log_rules", "instance", "sansregle"}, constante(0)}})
	l := b.c.ligneFluxAgents(ctx, agents, fin)
	if l.Etat != "attention" || !strings.HasSuffix(l.Alerte, " : arrete") || !strings.Contains(l.Sous, "1 machine sans règle") ||
		l.Chiffres[0].Valeur != "1" || l.Chiffres[1].Valeur != "12" {
		t.Errorf("%+v", l)
	}
	// Machine muette : déjà signalée par la ligne « Agents ».
	agents[1].VuLe = fin.Add(-time.Hour).Unix()
	if l := b.c.ligneFluxAgents(ctx, agents, fin); l.Etat != "ok" {
		t.Errorf("machine muette signalée deux fois : %+v", l)
	}
}

// Collecteur (SPEC § 336) : OPNsense qui n'envoie plus rien depuis 24 h.
func TestSanteFluxCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	fin := b.h.maintenant()
	m := flotte.InfoMachine{Nom: "col", VuLe: fin.Unix()}
	simuler := func(blocages, filterlog func(age time.Duration) float64) {
		t.Helper()
		b = nouveauBanc(t) // les résultats des requêtes sont gardés une minute
		db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		app := db.Appender(ctx)
		for age := 5 * 24 * time.Hour; age >= 0; age -= 10 * time.Minute {
			ts := fin.Add(-age).UnixMilli()
			if _, err := app.Append(0, labels.FromStrings("__name__", "mirador_collecteur_flux_bloques_total", "instance", "col"), ts, blocages(age)); err != nil {
				t.Fatal(err)
			}
			_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_collecteur_syslog_refus_total", "instance", "col", "motif", "filterlog"), ts, filterlog(age))
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
		b.c.lecteur = alertes.NouveauLecteur(db, nil)
	}
	fixe := func(time.Duration) float64 { return 0 }
	monte := func(age time.Duration) float64 { return 1000 - age.Hours() }
	arrete := func(age time.Duration) float64 { return 1000 - max(age, 25*time.Hour).Hours() }
	for _, x := range []struct {
		nom, etat, morceau  string
		blocages, filterlog func(time.Duration) float64
	}{
		{"pas d'OPNsense", "eteint", "aucune ligne", fixe, fixe},
		{"actif", "ok", "comptées", monte, monte},
		{"rien d'Internet", "ok", "aucun blocage", fixe, monte},
		{"arrêté", "attention", "vérifier", arrete, arrete},
	} {
		simuler(x.blocages, x.filterlog)
		if l := b.c.ligneFluxCollecteur(ctx, m, fin); l.Etat != x.etat || !strings.Contains(l.Sous, x.morceau) || (x.etat == "attention") != (l.Alerte != "") {
			t.Errorf("%s : %+v", x.nom, l)
		}
	}
	// Collecteur muet : déjà signalé par sa première ligne.
	m.VuLe = fin.Add(-time.Hour).Unix()
	simuler(arrete, arrete)
	if l := b.c.ligneFluxCollecteur(ctx, m, fin); l.Etat != "eteint" {
		t.Errorf("collecteur muet : %+v", l)
	}
}
