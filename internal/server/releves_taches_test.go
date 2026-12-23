// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/prometheus/prometheus/storage"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
	"mirador-stack/internal/server/stockage/metriques"
	"mirador-stack/internal/server/taches"
)

// serveurSansEcoute : juste ce que lit interne.tour ; ni port ouvert, ni
// boucle de fond.
func serveurSansEcoute(t *testing.T) *Serveur {
	t.Helper()
	s := &Serveur{journal: slog.New(slog.DiscardHandler), debut: time.Now()}
	s.cfg.Donnees = t.TempDir()
	var err error
	if s.db, err = base.Ouvrir(s.chemin("mirador.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.db.Close() })
	if _, err = base.Migrer(context.Background(), s.db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if s.met, err = metriques.Ouvrir(metriques.Options{Dossier: filepath.Join(s.cfg.Donnees, "metriques")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.met.Fermer() })
	if s.jx, err = journaux.Ouvrir(journaux.Options{Dossier: filepath.Join(s.cfg.Donnees, "logs")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.jx.Fermer() })
	s.ing = ingestion.Nouvelle(ingestion.Options{DB: s.db, Metriques: s.met, Logs: s.jx, Journal: s.journal, Series: ingestion.LimitesSeriesDefaut()})
	return s
}

// Relevés des tâches de tout le parc : une machine à son quota de 2 000
// séries par nom ne cache pas les tâches des autres ; une lecture en échec
// garde les derniers relevés et ne note aucune exécution.
func TestTachesReleveParc(t *testing.T) {
	ctx := context.Background()
	s := serveurSansEcoute(t)
	t0 := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	serie := func(nom, instance, tache string, t time.Time, v float64) stockage.Serie {
		return stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: instance}, {Nom: "job", Valeur: "node"},
			{Nom: "source", Valeur: "systemd"}, {Nom: "tache", Valeur: tache}}, Points: []stockage.Point{{T: t.UnixMilli(), V: v}}}
	}
	// envoyer : ce que les deux machines envoient à l'instant t.
	envoyer := func(quand, fin, prochaine time.Time, code float64) {
		t.Helper()
		ss := []stockage.Serie{
			serie("mirador_tache_fin_timestamp_seconds", "web1", "restic.timer", quand, float64(fin.Unix())),
			serie("mirador_tache_prochaine_timestamp_seconds", "web1", "restic.timer", quand, float64(prochaine.Unix())),
			serie("mirador_tache_code", "web1", "restic.timer", quand, code),
		}
		for n := range alertes.LecteurSeriesMax {
			x := "x" + strconv.Itoa(n)
			ss = append(ss, serie("mirador_tache_prochaine_timestamp_seconds", "bavarde", x, quand, float64(quand.Unix())),
				serie("mirador_tache_code", "bavarde", x, quand, 0))
		}
		if err := s.met.Ecrire(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
	if err := taches.Suivre(ctx, s.db, taches.Tache{Nom: "restic.timer", Source: "systemd", Machine: "web1", Marge: time.Hour, Gravite: "warning"}, t0.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	panne := false
	i := &interne{s: s, lecteur: alertes.NouveauLecteur(storage.QueryableFunc(func(mint, maxt int64) (storage.Querier, error) {
		if panne {
			return nil, errors.New("panne simulée")
		}
		return s.met.Requetes().Querier(mint, maxt)
	}), nil)}
	lecteur := alertes.NouveauLecteur(s.met.Requetes(), nil)
	cle := taches.CleAgent("web1", "systemd", "restic.timer")
	verifier := func(quoi string, quand, prochaine time.Time, codes ...int) {
		t.Helper()
		const expr = `mirador_tache_echeance_timestamp_seconds{instance="web1"}`
		// Écrite à ce tour (pas le point du tour d'avant).
		if e, err := lecteur.Instant(ctx, "timestamp("+expr+")", quand); err != nil || len(e) != 1 || int64(e[0].Valeur) != quand.Unix() {
			t.Fatalf("%s : échéance pas écrite à ce tour (%v, %v)", quoi, e, err)
		}
		if e, err := lecteur.Instant(ctx, expr, quand); err != nil || len(e) != 1 || int64(e[0].Valeur) != prochaine.Add(time.Hour).Unix() {
			t.Fatalf("%s : échéance fausse (%v, %v)", quoi, e, err)
		}
		h, err := taches.Historiques(ctx, s.db, []string{cle}, 10)
		if err != nil || len(h[cle]) != len(codes) {
			t.Fatalf("%s : %d exécution(s) notée(s), %d attendue(s) (%v)", quoi, len(h[cle]), len(codes), err)
		}
		for k, c := range codes { // la plus récente d'abord
			if h[cle][k].Code != c {
				t.Errorf("%s : exécution %d notée avec le code %d, attendu %d", quoi, k, h[cle][k].Code, c)
			}
		}
	}

	// En retard (prévue il y a 3 h, marge 1 h), dernière exécution : code 3.
	avant := t0.Add(-3 * time.Hour)
	envoyer(t0, t0.Add(-27*time.Hour), avant, 3)
	i.tour(ctx, t0)
	verifier("une machine à 2 000 séries", t0, avant, 3)

	// Lecture en échec pendant qu'une nouvelle exécution (code 5) arrive : le
	// retard reste, rien n'est noté.
	t1, demain := t0.Add(time.Minute), t0.Add(24*time.Hour)
	envoyer(t1, t1, demain, 5)
	panne = true
	i.tour(ctx, t1)
	verifier("lecture en échec", t1, avant, 3)

	// Lecture revenue : l'exécution est notée, avec son vrai code.
	t2 := t1.Add(time.Minute)
	panne = false
	i.tour(ctx, t2)
	verifier("lecture revenue", t2, demain, 5, 3)
	if n := len(i.relevesSuivies); n != 1 {
		t.Errorf("%d relevés gardés en mémoire, 1 attendu (tâches suivies seulement)", n)
	}
}
