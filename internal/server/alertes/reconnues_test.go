// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Fermer (« C'est moi », SPEC § 606) : fin tout de suite et une seule fois,
// même si la série reste lisible ; les autres alertes restent ; le même
// événement revenu plus tard ouvre une nouvelle alerte.
func TestFermerALaMain(t *testing.T) {
	ctx := context.Background()
	db, donnees := baseTest(t), tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "CompteModifie", Expr: `max by (instance, detail) (mirador_cyber_changement) == 1`,
		Absence: AbsenceFermer, Gravite: Avertissement, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	ecrire := func(machine string, debut, fin time.Duration) {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_cyber_changement", "instance", machine, "detail", "Compte créé : lea"),
			t0.Add(debut), t0.Add(fin), time.Minute, func(time.Time) float64 { return 1 })
	}
	ecrire("web1", 0, 2*time.Minute)
	ecrire("web2", 0, 20*time.Minute)
	rec := &recepteurTest{}
	t1 := t0
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec, Maintenant: func() time.Time { return t1 }})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	evaluer := func(d time.Duration) []Evenement {
		t1 = t0.Add(d)
		m.EvaluerTout(ctx, t1)
		return rec.vider()
	}
	if evs := evaluer(2 * time.Minute); len(evs) != 2 {
		t.Fatalf("2 débuts attendus : %v", evs)
	}
	var id int64
	for _, a := range m.EnCours() {
		if a.Machine() == "web1" {
			id = a.ID
		}
	}
	if n := m.Fermer(ctx, 0, 9999); n != 0 || len(m.EnCours()) != 2 {
		t.Fatalf("numéros inconnus : %d fermée(s)", n)
	}
	if n := m.Fermer(ctx, id); n != 1 || m.Fermer(ctx, id) != 0 {
		t.Fatalf("une fermeture attendue : %d", n)
	}
	if evs := rec.vider(); len(evs) != 1 || evs[0].Type != "fin" || evs[0].Alerte.Machine() != "web1" {
		t.Fatalf("fin de web1 attendue : %v", evs)
	}
	if a, err := LireAlerte(ctx, db, id); err != nil || a.Etat != Resolue {
		t.Fatalf("en base : %v %v", a.Etat, err)
	}
	for _, d := range []time.Duration{2*time.Minute + 30*time.Second, 4 * time.Minute, 6*time.Minute + 30*time.Second} {
		if evs := evaluer(d); len(evs) != 0 || len(m.EnCours()) != 1 {
			t.Fatalf("à %s : %v", d, evs)
		}
	}
	// De nouveau modifié : nouvelle alerte, la marque est oubliée.
	ecrire("web1", 10*time.Minute, 12*time.Minute)
	if evs := evaluer(11 * time.Minute); len(evs) != 1 || evs[0].Type != "debut" || evs[0].Alerte.Machine() != "web1" {
		t.Fatalf("nouveau début attendu : %v", evs)
	}
	if len(m.reconnues) != 0 {
		t.Errorf("marque gardée : %v", m.reconnues)
	}
}
