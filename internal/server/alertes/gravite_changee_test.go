// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Revue du 17/12 (SPEC § 232) : changer la gravité ou les étiquettes d'une
// règle ne ferme plus ses alertes en cours (fausse fin, puis nouvelle
// alerte qui attendait toute la durée « pour », prise en charge perdue).
// L'alerte garde ses étiquettes jusqu'à sa fin ; la suivante prend les
// nouvelles.
func TestGraviteChangeeGardeAlerteEnCours(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	r := Regle{Nom: "Disque", Expr: `x > 1`, Pour: Duree(5 * time.Minute), Gravite: Avertissement, Active: true}
	if _, err := Enregistrer(ctx, db, []Regle{r}, "test", t0); err != nil {
		t.Fatal(err)
	}
	// Condition vraie 20 min, puis fausse.
	ecrirePoints(t, donnees, labels.FromStrings("__name__", "x", "instance", "pc1"), t0, t0.Add(40*time.Minute), 30*time.Second,
		func(x time.Time) float64 {
			if x.Before(t0.Add(20 * time.Minute)) {
				return 2
			}
			return 0
		})
	rec := &recepteurTest{}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour) // pas de période de grâce
	m.EvaluerTout(ctx, t0)
	m.EvaluerTout(ctx, t0.Add(6*time.Minute))
	if evs := rec.vider(); len(evs) != 1 || evs[0].Type != "debut" {
		t.Fatalf("début attendu : %+v", evs)
	}
	// Gravité et étiquette changées pendant l'alerte.
	r.Gravite, r.Etiquettes = Critique, map[string]string{"equipe": "infra"}
	if _, err := Enregistrer(ctx, db, []Regle{r}, "test", t0); err != nil {
		t.Fatal(err)
	}
	if err := m.Recharger(ctx); err != nil {
		t.Fatal(err)
	}
	m.EvaluerTout(ctx, t0.Add(7*time.Minute))
	if evs := rec.vider(); len(evs) != 0 {
		t.Fatalf("aucun événement attendu (condition toujours vraie) : %+v", evs)
	}
	en := m.EnCours()
	if len(en) != 1 || en[0].Etat != Active || en[0].Gravite != Avertissement {
		t.Fatalf("alerte en cours gardée telle quelle attendue : %+v", en)
	}
	// Condition fausse : une seule fin, avec la gravité de son début.
	m.EvaluerTout(ctx, t0.Add(25*time.Minute))
	evs := rec.vider()
	if len(evs) != 1 || evs[0].Type != "fin" || evs[0].Alerte.Gravite != Avertissement {
		t.Fatalf("une fin « avertissement » attendue : %+v", evs)
	}
}
