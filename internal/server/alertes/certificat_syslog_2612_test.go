// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"
)

// SPEC § 391 : la règle suit la durée du certificat, et la règle déjà en
// base est corrigée une fois, sauf si l'utilisateur l'a changée.
func TestCertificatSyslogCourt(t *testing.T) {
	ctx := context.Background()
	donnees, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer donnees.Close()
	t0 := time.Unix(1_790_000_000, 0)
	app := donnees.Appender(ctx)
	for m, x := range map[string][2]time.Duration{ // reste, limite
		"court":    {20 * time.Hour, 224 * time.Minute},
		"court-ko": {2 * time.Hour, 224 * time.Minute},
		"long":     {15 * 24 * time.Hour, 14 * 24 * time.Hour},
		"long-ko":  {13 * 24 * time.Hour, 14 * 24 * time.Hour},
	} {
		for nom, v := range map[string]float64{"mirador_collecteur_certificat_fin_timestamp_seconds": float64(t0.Add(x[0]).Unix()),
			"mirador_collecteur_certificat_alerte_secondes": x[1].Seconds()} {
			if _, err := app.Append(0, labels.FromStrings("__name__", nom, "instance", m), t0.UnixMilli(), v); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	r := regleFournie(t, "CertificatSyslogBientotExpire")
	ech, err := NouveauLecteur(donnees, nil).Instant(ctx, r.Expr, t0)
	if err != nil {
		t.Fatal(err)
	}
	vus := map[string]float64{}
	for _, e := range ech {
		vus[e.Etiquettes.Get("instance")] = e.Valeur
	}
	if len(vus) != 2 || vus["long-ko"] != 13 || vus["court-ko"] == 0 {
		t.Errorf("en alerte : %v", vus)
	}

	db := baseTest(t)
	vieille := r
	vieille.Expr, vieille.Description = "(mirador_collecteur_certificat_fin_timestamp_seconds - time()) / 86400 < 14", descrCertificatSyslog0351
	if _, err := Enregistrer(ctx, db, []Regle{vieille}, "test", t0); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != 1 {
		t.Fatalf("corrigées : %d, %v", n, err)
	}
	l, _ := ListerRegles(ctx, db)
	if len(l) != 1 || l[0].Expr != r.Expr || l[0].Description != r.Description {
		t.Errorf("règle : %+v", l)
	}
	vieille.Expr = "(mirador_collecteur_certificat_fin_timestamp_seconds - time()) / 86400 < 5"
	if _, err := Enregistrer(ctx, db, []Regle{vieille}, "test", t0); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != 0 {
		t.Errorf("seuil de l'utilisateur changé : %d, %v", n, err)
	}
}
