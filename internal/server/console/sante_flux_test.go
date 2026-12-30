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

	"mirador-stack/internal/i18n"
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

// Script mirador-blocage des VPS (SPEC § 336) : sa propre ligne, et pas
// signalé une seconde fois sur la ligne « Liste de blocage » du serveur.
func TestSanteScriptBlocage(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	if l := b.c.ligneScriptBlocage(ctx, m); l.Etat != "eteint" || !strings.Contains(l.Sous, "pas publiée") {
		t.Errorf("liste pas publiée : %+v", l)
	}
	r := blocageDefaut()
	r.Actif = true
	_, r.Jeton, _ = nouveauJetonBlocage()
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	b.c.chargerLecteurs(ctx, m.Add(-24*time.Hour)) // serveur en marche depuis la veille
	ip := func(n string) netip.Addr { return netip.MustParseAddr("198.51.100." + n) }
	b.c.noterLecture(ctx, "", ip("9"), 0, 1, m) // curl à la main
	for k := 8; k >= 0; k-- {                   // OPNsense et deux scripts, toutes les 15 min
		b.c.noterLecture(ctx, "", ip("1"), 0, 0, m.Add(-time.Duration(k)*15*time.Minute-10*time.Hour))
	}
	if l := b.c.ligneScriptBlocage(ctx, m); l.Etat != "eteint" || !strings.Contains(l.Sous, "pas installé") {
		t.Errorf("aucun script : %+v", l)
	}
	for k := 8; k >= 0; k-- {
		b.c.noterLecture(ctx, "vps1", ip("4"), 10, versionNecessaire, m.Add(-time.Duration(k)*15*time.Minute-5*time.Minute))
		b.c.noterLecture(ctx, "vps2", ip("5"), 0, versionNecessaire, m.Add(-time.Duration(k)*15*time.Minute))
	}
	l := b.c.ligneScriptBlocage(ctx, m)
	if l.Etat != "ok" || !l.Root || !strings.HasSuffix(l.Sous, "vps1 · vps2") || l.Chiffres[0].Valeur != "2 / 2" || l.Chiffres[1].Valeur != "5 min" || l.Chiffres[2].Valeur != "90" {
		t.Errorf("à jour : %+v", l)
	}
	// vps2 s'arrête : signalé ici, pas sur la ligne du serveur, qui garde OPNsense.
	for k := 1; k <= 16; k++ {
		b.c.noterLecture(ctx, "vps1", ip("4"), 0, versionNecessaire, m.Add(time.Duration(k)*15*time.Minute))
	}
	m = m.Add(4 * time.Hour)
	if l := b.c.ligneScriptBlocage(ctx, m); l.Etat != "attention" || !strings.HasSuffix(l.Alerte, " : vps2") || l.Chiffres[0].Valeur != "1 / 2" {
		t.Errorf("vps2 arrêté : %+v", l)
	}
	if l := b.c.ligneListeBlocage(ctx, m); l.Etat != "attention" || !strings.HasSuffix(l.Alerte, " : 198.51.100.1") {
		t.Errorf("ligne du serveur : %+v", l)
	}
	// Script trop vieux.
	for k := 0; k <= 8; k++ {
		b.c.noterLecture(ctx, "vps2", ip("5"), 0, versionNecessaire-1, m)
	}
	if l := b.c.ligneScriptBlocage(ctx, m); l.Etat != "attention" || !strings.Contains(l.Alerte, "trop vieux") {
		t.Errorf("vieux script : %+v", l)
	}
	d := b.c.calculerSante(ctx, m)
	traduireSante(i18n.EN, &d)
	for _, k := range d.Cartes {
		for _, l := range k.Lignes {
			if strings.HasPrefix(l.Nom, "mirador-blocage") {
				if l.Nom != "mirador-blocage (blocklist)" || !strings.HasPrefix(l.Alerte, "script too old") || !strings.HasPrefix(l.RootAide, "Runs as root") {
					t.Errorf("anglais : %+v", l)
				}
				return
			}
		}
	}
	t.Error("ligne absente de la page")
}

// Bloc « Sources » (SPEC § 549) : chaque état dit ce qui est reçu et ce que
// le chiffre ne compte pas.
func TestEtatsSources(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	fin := b.h.maintenant()
	h := fin.Add(-2 * time.Hour)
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
	e := mag("e.db")
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, mag("s.db"))
	for _, pf := range []string{"boitier", "limitee", "libre"} {
		e.Recevoir(pf, protocole.FluxBloque{Sens: "entrant", IP: netip.MustParseAddr("203.0.113.5"), Port: 22, Proto: "tcp", N: 3}, h)
	}
	e.Ecrire(ctx, true)
	outil := func(m string) serieTest {
		return serieTest{[]string{"__name__", "node_firewall_input_rules", "instance", m, "tool", "nftables"}, constante(1)}
	}
	serie := func(nom, m string, v float64) serieTest {
		return serieTest{[]string{"__name__", nom, "instance", m}, constante(v)}
	}
	b.metriquesSimulees(t, []serieTest{
		outil("limitee"), outil("libre"), outil("calme"), outil("sansregle"),
		serie("node_firewall_log_rules", "limitee", 2), serie("node_firewall_log_rules", "libre", 1), serie("node_firewall_log_rules_unlimited", "libre", 1),
		serie("node_firewall_log_rules", "calme", 1), serie("node_firewall_log_rules", "sansregle", 0),
	})
	attendu := map[string][3]string{
		"boitier":   {"reçus par Mirador", "ok", ""},
		"limitee":   {"reçus par Mirador", "ok", "il peut y avoir plus de paquets bloqués"},
		"libre":     {"reçus par Mirador", "attention", "aucune limite de lignes"},
		"calme":     {"aucun blocage écrit en 24 h", "ok", "nombre de lignes limité"},
		"sansregle": {"aucun", "erreur", "règle LOG à ajouter"},
	}
	lignes := b.c.tableauSources(ctx, fin)
	if len(lignes) != len(attendu) {
		t.Fatalf("%d lignes : %+v", len(lignes), lignes)
	}
	for _, l := range lignes {
		if a := attendu[l.Machine]; l.Journal != a[0] || l.Classe != a[1] || !strings.Contains(l.Detail, a[2]) {
			t.Errorf("%s : %q %q %q", l.Machine, l.Journal, l.Classe, l.Detail)
		}
	}
}
