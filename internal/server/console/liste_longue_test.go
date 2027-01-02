// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/taches"
)

// Listes très longues (SPEC § 625) : le serveur envoie les premières lignes et
// toutes celles à problème ; les comptes, la recherche et « Tout afficher »
// portent sur la liste entière. Une liste courte est envoyée telle quelle.
func TestListesLonguesCoupees(t *testing.T) {
	const nb = listeEntiereMax + 50
	b, _ := bancMesures(t, "web1")
	m := b.h.maintenant()
	app := b.mesures.(*tsdb.DB).Appender(t.Context())
	serie := func(v float64, etq ...string) {
		t.Helper()
		if _, err := app.Append(0, labels.FromStrings(etq...), m.Add(-30*time.Second).UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
	}
	fin := m.Add(-2 * time.Hour)
	for n := range nb {
		nom := fmt.Sprintf("%03d", n)
		// Le dernier de chaque liste est en panne : hors des premiers, montré quand même.
		panne := 0.0
		if n == nb-1 {
			panne = 1
		}
		serie(1, "__name__", "node_docker_container_running", "instance", "web1", "name", "app"+nom, "project", "projet"+nom[:2])
		serie(1-panne, "__name__", "node_docker_container_healthy", "instance", "web1", "name", "app"+nom, "project", "projet"+nom[:2])
		for _, prefixe := range []string{"suivie", "vue"} {
			serie(float64(fin.Unix()), "__name__", "mirador_tache_fin_timestamp_seconds", "instance", "web1", "source", "systemd", "tache", prefixe+nom+".timer")
			serie(panne, "__name__", "mirador_tache_code", "instance", "web1", "source", "systemd", "tache", prefixe+nom+".timer")
		}
		if err := taches.Suivre(t.Context(), b.db, taches.Tache{Source: "systemd", Machine: "web1", Nom: "suivie" + nom + ".timer", Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}, m.Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	for n := range nb {
		b.executer(t, `INSERT INTO machines(nom, statut, cree_le) VALUES (?, 'approuvee', ?)`, fmt.Sprintf("srv%03d", n), m.Add(-60*24*time.Hour).Unix())
	}
	// Une machine arrêtée deux jours : seule sous l'objectif.
	b.executer(t, `INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin, resume)
		VALUES ('AgentMuet', '{"alertname":"AgentMuet","instance":"srv349"}', 'critical', 'resolue', ?, ?, ?, '')`,
		m.Add(-72*time.Hour).UnixMilli(), m.Add(-72*time.Hour).UnixMilli(), m.Add(-24*time.Hour).UnixMilli())
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(chemin string) string {
		t.Helper()
		_, corps, _ := b.get(cl, chemin)
		return corps
	}
	const coupee = "data-liste-coupee"
	cas := []struct {
		chemin, ligne string // ligne : ce qui compte une ligne
		montrees      int
		contient      []string
		absent        []string
	}{
		// 200 premières + la panne, dans les deux listes.
		{"/tasks", "<strong>suivie", listeMontrees, []string{"suivie349.timer", "suivie000.timer", "<small>350</small>", "350 tâches"}, []string{"suivie300.timer"}},
		{"/tasks", "<strong>vue", listeMontrees, []string{"vue349.timer", "350 tâches détectées", "/tasks?tout=1"}, []string{"vue300.timer"}},
		{"/tasks?tout=1", "<strong>suivie", nb, nil, []string{coupee}},
		{"/tasks?tout=1", "<strong>vue", nb, nil, nil},
		{"/tasks?ajout=1", "<strong>vue", listeMontrees, []string{"vue349.timer", "ajout=1&amp;tout=1"}, []string{"vue300.timer"}},
		{"/tasks?ajout=1&tout=1", "<strong>vue", nb, nil, []string{coupee}},
		// Recherche : toute la liste, même ce qui n'était pas montré.
		{"/tasks?q=300", "<strong>suivie", 1, []string{"suivie300.timer", "vue300.timer"}, []string{coupee}},
		{"/tasks?filtre=probleme", "<strong>suivie", 1, []string{"suivie349.timer"}, []string{coupee}},
		{"/containers?vue=liste", "<tr data-ct ", listeMontrees, []string{"<strong>app349</strong>", "<b>350</b>"}, []string{"<strong>app300</strong>"}},
		{"/containers?vue=liste&tout=1", "<tr data-ct ", nb, nil, []string{coupee}},
		// Par projet : groupes entiers, celui de la panne en tête.
		{"/containers?vue=projet", "<tr data-ct ", listeMontrees, []string{"<strong>app349</strong>", "<strong>app340</strong>"}, []string{"<strong>app300</strong>"}},
		{"/containers?vue=projet&tout=1", "<tr data-ct ", nb, nil, []string{coupee}},
		// Filtre de départ : ses lignes seulement ; rien ne manque de ce qui est
		// montré, la ligne « Tout afficher » est cachée.
		{"/containers?vue=liste&etat=problemes", "<tr data-ct ", 1, []string{"<strong>app349</strong>", coupee + " hidden"}, nil},
		{"/uptime", "barres-jours", listeMontrees + 1, []string{"<strong>srv349</strong>", "350 éléments sans arrêt"}, []string{"<strong>srv300</strong>"}},
		{"/uptime?tout=1", "barres-jours", nb + 1, nil, []string{coupee}},
	}
	for _, c := range cas {
		corps := page(c.chemin)
		if n := strings.Count(corps, c.ligne); n != c.montrees {
			t.Errorf("%s : %d lignes « %s », %d attendues", c.chemin, n, c.ligne, c.montrees)
		}
		for _, x := range c.contient {
			if !strings.Contains(corps, x) {
				t.Errorf("%s : « %s » absent", c.chemin, x)
			}
		}
		for _, x := range c.absent {
			if strings.Contains(corps, x) {
				t.Errorf("%s : « %s » en trop", c.chemin, x)
			}
		}
	}
	// Parc plus petit : tout est envoyé, sans ligne « Tout afficher ».
	b.executer(t, `DELETE FROM machines WHERE nom > 'srv200'`)
	if corps := page("/uptime"); strings.Contains(corps, coupee) || !strings.Contains(corps, "<strong>srv200</strong>") {
		t.Error("liste courte coupée")
	}
}
