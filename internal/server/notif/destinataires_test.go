// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Destinataires par site ou groupe (SPEC § 205) : le canal principal reçoit
// tout ; chaque destinataire reçoit seulement les alertes de ses machines,
// par le même canal, destination remplacée ; noté dans l'historique.
func TestDestinatairesParSite(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	horloge := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	for _, x := range [][3]string{{"web-lyon", "lyon", ""}, {"pbs", "lyon", "sauvegarde"}, {"web-paris", "paris", ""}} {
		if _, err := db.Exec(`INSERT INTO machines(nom, statut, site, groupe, cree_le) VALUES (?, 'approuvee', ?, ?, 1)`, x[0], x[1], x[2]); err != nil {
			t.Fatal(err)
		}
	}
	r := ReglagesDefaut()
	r.Mode = Actif
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234", Acquitter: true}
	r.Canaux.Ntfy = &Ntfy{Actif: true, URL: "https://ntfy.example.org/mirador"}
	r.Destinataires = []Destinataire{
		{Cible: "site:lyon", Canal: NomTelegram, Adresse: "-1005555"},
		{Cible: "groupe:sauvegarde", Canal: NomNtfy, Adresse: "sauvegardes"},
	}
	if err := EcrireReglages(ctx, db, r, cleTest, "test", horloge); err != nil {
		t.Fatal(err)
	}
	principal := &canalSimule{nom: NomTelegram}
	var mu sync.Mutex
	recus := map[string]*canalSimule{} // destination → canal simulé
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, Maintenant: func() time.Time { return horloge },
		DerniereEvaluationOK: func() time.Time { return horloge },
		Fabrique: func(c *Canaux, _ []byte) (map[string]Canal, error) {
			mu.Lock()
			defer mu.Unlock()
			out := map[string]Canal{}
			if c.Telegram != nil {
				if c.Telegram.Chat == "-1001234" {
					out[NomTelegram] = principal
				} else {
					if c.Telegram.Acquitter {
						t.Error("bouton Acquitter chez un destinataire")
					}
					recus["tg:"+c.Telegram.Chat] = &canalSimule{nom: NomTelegram}
					out[NomTelegram] = recus["tg:"+c.Telegram.Chat]
				}
			}
			if c.Ntfy != nil {
				out[NomNtfy] = &canalSimule{nom: NomNtfy}
				if c.Ntfy.URL != "https://ntfy.example.org/mirador" {
					recus["ntfy:"+c.Ntfy.URL] = out[NomNtfy].(*canalSimule)
				}
			}
			return out, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	alerte := func(id int64, machine, g string) alertes.Alerte {
		return alertes.Alerte{ID: id, Regle: "DisquePlein", Gravite: g, Etat: alertes.Active, ActiveLe: horloge,
			Etiquettes: labels.FromStrings("alertname", "DisquePlein", "instance", machine)}
	}
	m := &Message{Le: horloge, Groupe: "DisquePlein", Gravite: alertes.Critique, Type: TypeAlerte, Nouvelles: 3,
		Actives: []alertes.Alerte{alerte(1, "web-paris", alertes.Critique), alerte(2, "web-lyon", alertes.Avertissement), alerte(3, "pbs", alertes.Avertissement)}}
	p.Envoyer(ctx, m, nil)

	// Principal : tout.
	if l := principal.vider(); len(l) != 1 || !strings.Contains(l[0], "web-paris") || !strings.Contains(l[0], "web-lyon") {
		t.Fatalf("principal : %v", l)
	}
	mu.Lock()
	lyon, sauv := recus["tg:-1005555"], recus["ntfy:https://ntfy.example.org/sauvegardes"]
	mu.Unlock()
	if lyon == nil || sauv == nil {
		t.Fatalf("destinataires non contactés : %v", recus)
	}
	// Lyon : web-lyon et pbs, pas web-paris ; gravité recalculée.
	if l := lyon.vider(); len(l) != 1 || strings.Contains(l[0], "web-paris") || !strings.Contains(l[0], "web-lyon") || !strings.Contains(l[0], "pbs") {
		t.Errorf("site lyon : %v", l)
	}
	// Groupe sauvegarde : pbs seulement (même serveur ntfy, autre sujet).
	if l := sauv.vider(); len(l) != 1 || !strings.Contains(l[0], "pbs") || strings.Contains(l[0], "web-lyon") {
		t.Errorf("groupe sauvegarde : %v", l)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM envois WHERE canal IN ('telegram → site:lyon', 'ntfy → groupe:sauvegarde') AND statut = 'ok'`).Scan(&n)
	if n != 2 {
		t.Errorf("historique : %d envois notés, 2 attendus", n)
	}

	// Alerte de Paris seule : aucun destinataire.
	mu.Lock()
	recus = map[string]*canalSimule{}
	mu.Unlock()
	p.Envoyer(ctx, &Message{Le: horloge, Groupe: "x", Gravite: alertes.Critique, Type: TypeAlerte, Nouvelles: 1,
		Actives: []alertes.Alerte{alerte(4, "web-paris", alertes.Critique)}}, nil)
	mu.Lock()
	if len(recus) != 0 {
		t.Errorf("Paris seule : destinataires contactés %v", recus)
	}
	mu.Unlock()

	// Test d'un destinataire (page Notifications).
	if err := p.TesterDestinataire(ctx, 0); err != nil {
		t.Errorf("test : %v", err)
	}
	if p.TesterDestinataire(ctx, 9) == nil {
		t.Error("test d'un destinataire inconnu accepté")
	}
}

// Validation : cibles, adresses et canaux refusés ; canal pas réglé.
func TestDestinatairesValidation(t *testing.T) {
	bons := []Destinataire{
		{Cible: "site:lyon", Canal: NomTelegram, Adresse: "-1001234567"},
		{Cible: "groupe:web", Canal: NomTelegram, Adresse: "@equipe_lyon"},
		{Cible: "site:paris", Canal: NomEmail, Adresse: "a@exemple.fr; b@exemple.fr"},
		{Cible: "site:paris", Canal: NomNtfy, Adresse: "alertes-paris"},
	}
	for i := range bons {
		if err := bons[i].Valider(); err != nil {
			t.Errorf("%+v refusé : %v", bons[i], err)
		}
	}
	if bons[2].Adresse != "a@exemple.fr, b@exemple.fr" {
		t.Errorf("adresses e-mail : %q", bons[2].Adresse)
	}
	for _, d := range []Destinataire{
		{Cible: "lyon", Canal: NomTelegram, Adresse: "-1001"},
		{Cible: "site:../x", Canal: NomTelegram, Adresse: "-1001"},
		{Cible: "site:lyon", Canal: NomOlvid, Adresse: "x"},
		{Cible: "site:lyon", Canal: NomTelegram, Adresse: "abc"},
		{Cible: "site:lyon", Canal: NomEmail, Adresse: "pas une adresse"},
		{Cible: "site:lyon", Canal: NomNtfy, Adresse: "https://ailleurs.example/sujet"},
		{Cible: "site:lyon", Canal: NomNtfy, Adresse: "a/../b"},
	} {
		if d.Valider() == nil {
			t.Errorf("accepté : %+v", d)
		}
	}
	double := []Destinataire{bons[0], bons[0]}
	if validerDestinataires(double) == nil {
		t.Error("doublon accepté")
	}
	if _, err := canauxPour(Canaux{}, bons[3]); err == nil {
		t.Error("ntfy pas réglé : accepté")
	}
	// Message de mirador lui-même : jamais pour un destinataire.
	if (&Message{Systeme: "canal en panne"}).pourCible("site:lyon", nil) != nil {
		t.Error("message système envoyé à un destinataire")
	}
}

// Cause racine : retirée si elle cite une machine d'un autre site (SPEC § 316).
func TestCausesParCible(t *testing.T) {
	app := map[string][]string{"web1": {"site:lyon"}, "db1": {"site:paris"}}
	m := &Message{Actives: []alertes.Alerte{{Etiquettes: labels.FromStrings("instance", "web1")}},
		Causes: map[string]Cause{"a": {Texte: "x en boucle", machines: []string{"web1"}}, "b": {Texte: "db en boucle", Ligne: "secret", machines: []string{"web1", "db1"}}}}
	s := m.pourCible("site:lyon", app)
	if s == nil || len(s.Causes) != 1 || s.Causes["a"].Texte == "" || len(m.Causes) != 2 {
		t.Errorf("%+v", s)
	}
}
