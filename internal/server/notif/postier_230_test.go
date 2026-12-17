// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Revue du 16/12 (SPEC § 230.3) : un canal réglé mais hors de l'ordre
// d'envoi (ni principal ni secours) qui marche ne suffit pas à vider la
// file : avant, chaque tour retentait le principal en panne pour rien.
func TestFileCanalHorsOrdre(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	horloge := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	r := ReglagesDefaut()
	r.Mode = Actif
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
	r.Canaux.Ntfy = &Ntfy{Actif: true, URL: "https://ntfy.example.org/mirador"}
	r.Canaux.Secours = ""
	if err := EcrireReglages(ctx, db, r, cleTest, "test", horloge); err != nil {
		t.Fatal(err)
	}
	tg, nt := &canalSimule{nom: NomTelegram}, &canalSimule{nom: NomNtfy}
	tg.panne.Store(true)
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, Maintenant: func() time.Time { return horloge },
		DerniereEvaluationOK: func() time.Time { return horloge },
		Fabrique: func(c *Canaux, _ []byte) (map[string]Canal, error) {
			return map[string]Canal{NomTelegram: tg, NomNtfy: nt}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	a := alertes.Alerte{ID: 1, Regle: "A1", Gravite: alertes.Critique, Etat: alertes.Active, ActiveLe: horloge}
	p.Envoyer(ctx, &Message{Le: horloge, Groupe: "A1", Gravite: alertes.Critique, Type: TypeAlerte, Actives: []alertes.Alerte{a}, Nouvelles: 1}, nil)
	if n := p.TailleFile(ctx); n != 1 {
		t.Fatalf("file : %d", n)
	}
	compter := func() int {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM envois WHERE groupe = 'A1' AND statut = 'echec'`).Scan(&n)
		return n
	}
	// Quelques tours : le principal est reconnu en panne (anti-rebond).
	for range 5 {
		horloge = horloge.Add(time.Minute)
		p.Tour(ctx)
	}
	avant := compter()
	for range 3 {
		horloge = horloge.Add(time.Minute)
		p.Tour(ctx)
	}
	if n := compter(); n != avant {
		t.Fatalf("%d envoi(s) retenté(s) pour rien", n-avant)
	}
}
