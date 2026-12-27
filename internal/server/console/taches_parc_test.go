// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/taches"
)

// Tâches de tout le parc : une machine à son quota de 2 000 séries par nom ne
// fait pas passer pour « OK » la tâche en échec d'une autre ; une lecture en
// échec est dite, jamais prise pour « aucune tâche ».
func TestTachesUneMachineAuQuota(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	app := db.Appender(ctx)
	ajout := func(nom, instance, tache string, v float64) {
		if _, err := app.Append(0, labels.FromStrings("__name__", nom, "instance", instance, "job", "node", "source", "systemd", "tache", tache), m.UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
	}
	fin := m.Add(-2 * time.Hour)
	ajout("mirador_tache_fin_timestamp_seconds", "web1", "restic-backup.timer", float64(fin.Unix()))
	ajout("mirador_tache_code", "web1", "restic-backup.timer", 3)
	ajout("mirador_tache_fin_timestamp_seconds", "web1", "rapport-nuit.timer", float64(fin.Unix()))
	ajout("mirador_tache_code", "web1", "rapport-nuit.timer", 3)
	for n := range alertes.LecteurSeriesMax {
		ajout("mirador_tache_code", "bavarde", "x"+strconv.Itoa(n), 0)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	var panne atomic.Bool
	b.c.lecteur = alertes.NouveauLecteur(storage.QueryableFunc(func(mint, maxt int64) (storage.Querier, error) {
		if panne.Load() {
			return nil, errors.New("panne simulée")
		}
		return db.Querier(mint, maxt)
	}), nil)
	b.machinesApprouvees(t, "web1", "bavarde")
	// Une tâche par page : une sauvegarde est seulement dans Sauvegardes (SPEC § 452).
	parPage := map[string]string{"/tasks": "rapport-nuit.timer", "/backups": "restic-backup.timer"}
	for _, nom := range parPage {
		if err := taches.Suivre(ctx, b.db, taches.Tache{Source: "systemd", Machine: "web1", Nom: nom, Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}, m.Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	// La même expression saisie reste limitée, avant et après la lecture du
	// parc (cache partagé), et son erreur ne sert pas à la lecture du parc.
	limitee := func(quand string) {
		t.Helper()
		if _, err := b.c.instant(ctx, "mirador_tache_code", m); err == nil || !strings.Contains(err.Error(), "trop de séries") {
			t.Errorf("%s : expression saisie non limitée (%v)", quand, err)
		}
	}
	limitee("avant")
	if ech, err := b.c.instantParc(ctx, "mirador_tache_code", m); err != nil || len(ech) != alertes.LecteurSeriesMax+2 {
		t.Fatalf("lecture du parc : %d séries, %v", len(ech), err)
	}
	limitee("après")

	c, _ := b.premierAdmin("admin", mdpAdmin)
	const illisibles = "Relevés des tâches illisibles"
	for _, p := range []string{"/tasks", "/backups"} {
		code, page, _ := b.get(c, p)
		if code != http.StatusOK || !strings.Contains(page, parPage[p]) || !strings.Contains(page, "Échec · code 3") {
			t.Errorf("%s : tâche en échec absente (code %d)\n%s", p, code, extrait(page, parPage[p]))
		}
		if strings.Contains(page, illisibles) {
			t.Errorf("%s : message de lecture en échec sans raison", p)
		}
	}
	if txt := b.c.texteRapportSauv(ctx, m); strings.Contains(txt, illisibles) {
		t.Errorf("rapport : message sans raison\n%s", txt)
	}

	// Lecture en échec : message, et dernière exécution enregistrée avec son
	// vrai code.
	var noteur taches.Noteur
	for _, nom := range parPage {
		if err := noteur.Noter(ctx, b.db, taches.CleAgent("web1", "systemd", nom), taches.Releve{Fin: fin, Code: 3}); err != nil {
			t.Fatal(err)
		}
	}
	csrf := b.csrf(c, "/tasks")
	panne.Store(true)
	b.c.cache.mu.Lock()
	clear(b.c.cache.tout)
	b.c.cache.mu.Unlock()
	for _, p := range []string{"/tasks", "/backups", "/tasks/error?cle=" + url.QueryEscape("web1|systemd|restic-backup.timer")} {
		code, page, _ := b.get(c, p)
		if code != http.StatusOK || !strings.Contains(page, illisibles) || !strings.Contains(page, "Échec · code 3") {
			t.Errorf("%s : code %d, message %v, dernière exécution %v", p, code, strings.Contains(page, illisibles), strings.Contains(page, "Échec · code 3"))
		}
	}
	// Le refus d'un formulaire n'est pas remplacé par ce message.
	_, refus, _ := b.post(c, "/tasks", url.Values{"csrf": {csrf}, "action": {"creer"}, "nom": {"Script ventes"}, "periode": {"autre"}, "minutes": {"x"}, "marge": {"1"}})
	if !strings.Contains(refus, "Fréquence : nombre de minutes") {
		t.Errorf("refus du formulaire perdu\n%s", extrait(refus, `role="alert"`))
	}
	// Rapport de la semaine : sans page, le message y est écrit.
	if txt := b.c.texteRapportSauv(ctx, m); !strings.Contains(txt, illisibles) || strings.Contains(txt, "Rien à signaler") {
		t.Errorf("rapport : lecture en échec non dite\n%s", txt)
	}
	if !i18n.Connu(texteRelevesIllisibles) {
		t.Error("message sans traduction anglaise")
	}
}
