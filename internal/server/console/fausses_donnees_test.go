// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"context"
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/fluxbloques"
)

// Sonde envoyée par une autre machine que celle qui la fait (SPEC § 319).
func TestSondeActuelle(t *testing.T) {
	reglees := map[string]alertes.SondeConnue{"site": {Instance: "collecteur", Type: "http", Cible: "https://a.exemple/"}}
	for inst, veut := range map[string]bool{"collecteur": true, "pc": false} {
		etq := labels.FromStrings("sonde", "site", "instance", inst, "type", "http", "cible", "https://a.exemple/")
		if sondeActuelle(reglees, etq) != veut {
			t.Errorf("%s : attendu %v", inst, veut)
		}
	}
	if sondeActuelle(reglees, labels.FromStrings("sonde", "retiree")) || !sondeActuelle(nil, labels.EmptyLabels()) {
		t.Error("sonde retirée, ou liste illisible")
	}
}

// Copies : un serveur PBS en retard se voit même si l'autre est à jour.
func TestCopieEnRetardSurUnServeur(t *testing.T) {
	m := time.Now()
	c := copieVM{parPBS: map[string]time.Time{"pbs1": m.Add(-time.Hour), "pbs2": m.Add(-time.Hour)}}
	if c.pbsEnRetard(m) {
		t.Error("deux serveurs à jour : en retard")
	}
	c.parPBS["pbs2"] = m.Add(-pbsRetard - time.Hour)
	if !c.pbsEnRetard(m) {
		t.Error("serveur en retard caché par l'autre")
	}
}

// Liste de blocage (SPEC § 319) : l'adresse d'où une machine parle n'est
// jamais bloquée ; celle qu'elle dit seulement avoir se bloque à la main.
func TestBlocageAdresseAnnoncee(t *testing.T) {
	ctx := context.Background()
	b := nouveauBanc(t)
	db, err := base.Ouvrir(t.TempDir() + "/flux.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := b.h.maintenant()
	e, err := fluxbloques.Nouveau(ctx, fluxbloques.Options{DB: db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, e)
	mesures, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mesures.Close()
	app := mesures.Appender(ctx)
	if _, err := app.Append(0, labels.FromStrings("__name__", "mirador_adresse_info", "instance", "pc", "adresse", "45.0.0.3"), m.UnixMilli(), 1); err != nil {
		t.Fatal(err)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(mesures, nil)
	if _, err := b.c.db.Exec(`INSERT INTO machines(id, nom, statut, cree_le, derniere_ip) VALUES (9001, 'vps-x', 'approuvee', 1, '45.0.0.4')`); err != nil {
		t.Fatal(err)
	}
	r := blocageDefaut()
	r.Ajouts = []AjoutBlocage{{IP: "45.0.0.3", Jusqu: m.Add(time.Hour).Unix()}, {IP: "45.0.0.4", Jusqu: m.Add(time.Hour).Unix()}}
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	l, err := b.c.listeBlocage(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Publiees) != 1 || !strings.Contains(strings.Join(l.Publiees, " "), "45.0.0.3") {
		t.Errorf("publiées : %v, attendu 45.0.0.3 seule", l.Publiees)
	}
}

// Export du schéma (SPEC § 320) : aucune case n'est lue comme une formule.
func TestSchemaCSVSansFormule(t *testing.T) {
	b := nouveauBanc(t)
	q := &req{t: b.h.maintenant()}
	var w bytes.Buffer
	g := &grapheSchema{Elements: []elementGraphe{{ID: "a", Genre: "machine", Nom: "=1+1", IP: "@x", MAC: "+1", Infos: map[string]string{"k": "v\t=2"}}}}
	if err := ecrireCSV(&w, q, g); err != nil {
		t.Fatal(err)
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.String(), "\ufeff")))
	r.Comma = ';'
	lignes, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lignes {
		for _, c := range l {
			if c != "" && strings.ContainsAny(c[:1], "=+-@") || strings.Contains(c, "\t=") {
				t.Errorf("formule : %q", c)
			}
		}
	}
}
