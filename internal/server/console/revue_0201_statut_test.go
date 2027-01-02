// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/servicesmetier"
)

// Page de statut publique (revue du 02/01/2027) : sans mesure lisible, l'alerte
// en cours fait foi ; sans rien, « État inconnu » et jamais un bandeau vert.
// Un redémarrage de quelques minutes ne change pas l'état montré.
func TestStatutSansMesure(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	var apps []servicesmetier.Service
	var noms []string
	for _, n := range []string{"Nextcloud", "Photos"} {
		noms = append(noms, n)
		apps = append(apps, servicesmetier.Service{Nom: n, Composants: []servicesmetier.Composant{{Sorte: servicesmetier.Machine, Nom: "nas", Cle: true}}})
	}
	if err := servicesmetier.Enregistrer(ctx, b.db, apps, "test", "", m); err != nil {
		t.Fatal(err)
	}
	lire := func(l i18n.Langue) donneesStatut {
		return b.c.donneesStatut(ctx, ReglagesStatut{Applications: noms}, m, l)
	}

	// Ni mesure, ni alerte.
	d := lire(i18n.FR)
	if d.Bandeau != "État des services inconnu pour le moment" || d.ClasseBand != "n" || d.Apps[0].Texte != "État inconnu" || d.Apps[0].Classe != "n" {
		t.Errorf("rien de connu : %q (%s), %+v", d.Bandeau, d.ClasseBand, d.Apps[0].Texte)
	}
	if d = lire(i18n.EN); d.Bandeau != "Service status unknown for now" || d.Apps[0].Texte != "Unknown state" {
		t.Errorf("en anglais : %q, %q", d.Bandeau, d.Apps[0].Texte)
	}

	// Alerte en cours : la panne se voit, même sans mesure.
	if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES
		('ApplicationEnPanne', '{"service":"Nextcloud"}', 'critical', 'active', ?, ?, 0)`, m.Add(-3*time.Hour).UnixMilli(), m.Add(-3*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if d = lire(i18n.FR); d.Bandeau != "Un service en panne : Nextcloud" || d.Apps[0].Classe != "k" || d.Apps[1].Classe != "n" {
		t.Errorf("alerte en cours : %q, %+v", d.Bandeau, d.Apps)
	}
	if _, err := b.db.Exec(`DELETE FROM alertes`); err != nil {
		t.Fatal(err)
	}

	// Serveur arrêté depuis 8 min : dernier état connu gardé. « Photos » n'a
	// jamais été mesurée : dite inconnue, le reste n'est pas vert pour autant.
	b.metriquesSimulees(t, []serieTest{{[]string{"__name__", "mirador_service_etat", "service", "Nextcloud"}, func(k int) float64 {
		if k > (25*60-8)*2 {
			return math.NaN() // pas de point
		}
		return 0
	}}})
	if d = lire(i18n.FR); d.Apps[0].Texte != "Fonctionne" || d.Bandeau != "Aucune panne connue · état inconnu : Photos" {
		t.Errorf("après un arrêt court : %q, %q", d.Apps[0].Texte, d.Bandeau)
	}
}

// Incident fini un autre jour : sa date de fin est écrite.
func TestStatutIncidentSurPlusieursJours(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	if err := servicesmetier.Enregistrer(ctx, b.db, []servicesmetier.Service{{Nom: "Nextcloud", Composants: []servicesmetier.Composant{{Sorte: servicesmetier.Machine, Nom: "nas"}}}}, "test", "", m); err != nil {
		t.Fatal(err)
	}
	loc := fuseau.Load()
	a := m.In(loc)
	midi := time.Date(a.Year(), a.Month(), a.Day(), 12, 0, 0, 0, loc).AddDate(0, 0, -5)
	for _, x := range [][2]time.Time{{midi, midi.Add(47 * time.Hour)}, {midi.Add(72 * time.Hour), midi.Add(73 * time.Hour)}} {
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES
			('ApplicationEnPanne', '{"service":"Nextcloud"}', 'critical', 'resolue', ?, ?, ?)`, x[0].UnixMilli(), x[0].UnixMilli(), x[1].UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	d := b.c.donneesStatut(ctx, ReglagesStatut{Applications: []string{"Nextcloud"}}, m, i18n.FR)
	if len(d.Incidents) != 2 {
		t.Fatalf("incidents : %+v", d.Incidents)
	}
	if !strings.Contains(d.Incidents[0].Quand, "12:00 → 13:00 (") {
		t.Errorf("même jour : %q", d.Incidents[0].Quand)
	}
	if fin := " → " + midi.Add(47*time.Hour).Format("02/01 15:04") + " ("; !strings.Contains(d.Incidents[1].Quand, fin) {
		t.Errorf("autre jour : %q, attendu %q", d.Incidents[1].Quand, fin)
	}
}
