// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// SondeEnEchec (SPEC § 224.9) : plus de « (-) » dans le résumé quand la
// sonde n'a pas de cible à part ; textes d'origine corrigés au démarrage,
// textes changés par l'utilisateur gardés.
func TestResumeSondeEnEchec(t *testing.T) {
	m, err := compilerModele(resumeSondeEnEchec)
	if err != nil {
		t.Fatal(err)
	}
	for cible, attendu := range map[string]string{"-": "Sonde TCP 9102 en échec", "": "Sonde TCP 9102 en échec",
		"pve1:9102": "Sonde TCP 9102 en échec (pve1:9102)"} {
		if v := remplir(m, "", map[string]string{"sonde": "TCP 9102", "cible": cible}, 0); v != attendu {
			t.Errorf("cible %q : %q, attendu %q", cible, v, attendu)
		}
	}
	ctx := context.Background()
	db := baseTest(t)
	maintenant := time.Now()
	origine := Regle{Nom: "SondeEnEchec", Groupe: "sondes", Intervalle: Duree(30 * time.Second), Expr: ExprSondeEnEchec,
		Gravite: Critique, Active: true, Resume: resumeSondeEnEchec0712, Description: descrSondeEnEchec0712}
	if _, err := Enregistrer(ctx, db, []Regle{origine}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, maintenant); err != nil || n != 1 {
		t.Fatalf("correction : %d, %v", n, err)
	}
	rs, _ := ListerRegles(ctx, db)
	if rs[0].Resume != resumeSondeEnEchec || !strings.Contains(rs[0].Description, "page de l'alerte") {
		t.Errorf("textes non corrigés : %q / %q", rs[0].Resume, rs[0].Description)
	}
	// Résumé changé par l'utilisateur : gardé.
	perso := origine
	perso.Resume = "Ma sonde {{ $labels.sonde }}"
	if _, err := Enregistrer(ctx, db, []Regle{perso}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	_, _ = CorrigerRegles(ctx, db, maintenant)
	rs, _ = ListerRegles(ctx, db)
	if rs[0].Resume != "Ma sonde {{ $labels.sonde }}" {
		t.Errorf("résumé de l'utilisateur écrasé : %q", rs[0].Resume)
	}
	// Lecteur absent ou autre règle : pas de raison.
	var l *Lecteur
	if l.RaisonAlerte(ctx, &Alerte{Regle: "SondeEnEchec"}, maintenant) != "" {
		t.Error("raison sans lecteur")
	}
}

// RaisonAlerte lit mirador_sonde_erreur : l'erreur la plus récente si elle
// a changé (deux séries visibles), rien pour une autre sonde.
func TestRaisonAlerteLue(t *testing.T) {
	db := tsdbTest(t)
	fin := time.Now().Truncate(time.Minute)
	nom := func(erreur string) labels.Labels {
		return labels.FromStrings("__name__", "mirador_sonde_erreur", "instance", "coll", "sonde", "web", "erreur", erreur)
	}
	ecrirePoints(t, db, nom("connexion refusée"), fin.Add(-4*time.Minute), fin.Add(-2*time.Minute), 30*time.Second, func(time.Time) float64 { return 1 })
	ecrirePoints(t, db, nom("délai dépassé"), fin.Add(-90*time.Second), fin, 30*time.Second, func(time.Time) float64 { return 1 })
	l := NouveauLecteur(db, nil)
	a := &Alerte{Regle: "SondeEnEchec", Etiquettes: labels.FromStrings("instance", "coll", "sonde", "web")}
	if r := l.RaisonAlerte(context.Background(), a, fin); r != "délai dépassé" {
		t.Errorf("raison : %q", r)
	}
	a.Etiquettes = labels.FromStrings("instance", "coll", "sonde", "autre")
	if r := l.RaisonAlerte(context.Background(), a, fin); r != "" {
		t.Errorf("autre sonde : %q", r)
	}
}
