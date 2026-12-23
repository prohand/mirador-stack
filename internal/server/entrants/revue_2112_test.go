// SPDX-License-Identifier: GPL-3.0-or-later

package entrants

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Revue du 21/12 (SPEC § 274) : titre gardé tant que l'alerte est ouverte,
// ancienne gravité fermée, fin à la main, désactivation, 500 ouvertes au plus.
func TestAlerteStableEtBornee(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	t0 := time.Unix(1_800_000_000, 0)
	id, _, err := Creer(ctx, db, Webhook{Nom: "J", Format: FormatJSON, Gravite: "warning"}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := Lire(ctx, db, id)
	appliquer := func(m Message) string {
		t.Helper()
		e, _, err := Appliquer(ctx, db, w, []Message{m}, t0, nil)
		if err != nil {
			t.Fatal(err)
		}
		return e[0]
	}
	lire := func() []Alerte {
		l, err := Alertes(ctx, db, []string{"nas"})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	appliquer(Message{Cle: "cpu", Titre: "CPU 91 %", Source: "nas", Gravite: "warning"})
	avant := lire()
	appliquer(Message{Cle: "cpu", Titre: "CPU 93 %", Source: "nas", Gravite: "warning", Texte: "93"})
	apres := lire()
	if apres[0].Titre != "CPU 91 %" || apres[0].Texte != "93" {
		t.Errorf("titre changé (fausse fin et nouvelle alerte) : %+v", apres[0])
	}
	if r := Remplacees(avant, apres, t0); len(r) != 0 {
		t.Errorf("rien n'a changé pour le moteur : %+v", r)
	}
	// Gravité montée : l'ancienne série passe à 0, la nouvelle est à 1.
	appliquer(Message{Cle: "cpu", Titre: "CPU 99 %", Source: "nas", Gravite: "critical"})
	r := Remplacees(apres, lire(), t0)
	if len(r) != 1 || r[0].Gravite != "warning" || Series(r, t0)[0].Points[0].V != 0 {
		t.Errorf("ancienne gravité : %+v", r)
	}

	// Fin à la main.
	if err := Terminer(ctx, db, id, "cpu", t0); err != nil {
		t.Fatal(err)
	}
	if Terminer(ctx, db, id, "cpu", t0) == nil {
		t.Error("terminée deux fois")
	}

	// 500 ouvertes au plus ; une fin libère une place.
	for i := range OuvertesMax {
		if e := appliquer(Message{Cle: fmt.Sprint("a", i), Titre: "x"}); e != EffetOuverte {
			t.Fatalf("%d : %s", i, e)
		}
	}
	if e := appliquer(Message{Cle: "trop", Titre: "x"}); e != EffetTrop {
		t.Errorf("au-delà de la limite : %s", e)
	}
	if e := appliquer(Message{Cle: "a1", Titre: "x"}); e != EffetGardee {
		t.Errorf("déjà ouverte : %s", e)
	}
	appliquer(Message{Cle: "a1", Titre: "x", Fin: true})
	if e := appliquer(Message{Cle: "trop", Titre: "x"}); e != EffetOuverte {
		t.Errorf("place libérée : %s", e)
	}

	// Désactivé : ses alertes se terminent.
	w.Actif = false
	if err := Modifier(ctx, db, w, t0); err != nil {
		t.Fatal(err)
	}
	if x, _ := Lire(ctx, db, id); x.Ouvertes != 0 {
		t.Errorf("%d alertes encore ouvertes", x.Ouvertes)
	}
}

// Machine choisie à la main puis sortie du parc : recherche d'après le nom.
func TestMachineChoisieDisparue(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	t0 := time.Unix(1_800_000_000, 0)
	id, _, _ := Creer(ctx, db, Webhook{Nom: "J", Format: FormatJSON, Gravite: "warning"}, "admin", t0)
	w, _ := Lire(ctx, db, id)
	if _, _, err := Appliquer(ctx, db, w, []Message{{Cle: "a", Titre: "x", Source: "nas"}}, t0, nil); err != nil {
		t.Fatal(err)
	}
	if err := ChoisirMachine(ctx, db, id, "nas", "vieux", false); err != nil {
		t.Fatal(err)
	}
	if l, _ := Alertes(ctx, db, []string{"nas", "vieux"}); l[0].Machine != "vieux" {
		t.Errorf("choix ignoré : %+v", l[0])
	}
	if l, _ := Alertes(ctx, db, []string{"nas"}); l[0].Machine != "nas" {
		t.Errorf("machine disparue gardée : %+v", l[0])
	}
}
