// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Page Logs simplifiée (SPEC § 267) : une barre (recherche d'abord, source
// et niveau dessous), niveau précis dans « Plus de filtres », menus
// « Recherches » et « Affichage », plus de rangées « Raccourcis » ni
// « Afficher ».
func TestPageLogsSimple(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	_ = jx.Ecrire(context.Background(), []stockage.Ligne{
		{T: m.Add(-3 * time.Minute).UnixMilli(), Msg: "disque plein", Champs: map[string]string{"host": "web1", "job": "journal", "unit": "cron.service", "level": "err"}},
		{T: m.Add(-2 * time.Minute).UnixMilli(), Msg: "tout va bien", Champs: map[string]string{"host": "web1", "job": "journal", "unit": "cron.service", "level": "info"}},
	})
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/logs?periode=1h")
	for _, attendu := range []string{
		`id="logs-form"`, `class="logs-menu logs-recherches"`, "Erreurs système (24 h)", "Enregistrer la recherche",
		`class="segment logs-niveaux"`, `Erreurs <b>1</b>`, `class="logs-menu logs-affichage"`,
		`name="limite" form="logs-form"`, `name="replier" value="non" form="logs-form"`, "glisser pour zoomer",
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	for _, absent := range []string{`class="logs-raccourcis"`, `class="logs-filtres-niveau"`, "Raccourcis :"} {
		if strings.Contains(corps, absent) {
			t.Errorf("page : %q encore là", absent)
		}
	}
	// Recherche d'abord ; le choix du niveau est dans « Plus de filtres », replié.
	i, j, k := strings.Index(corps, `name="q"`), strings.Index(corps, `class="logs-plus"`), strings.Index(corps, `<select name="level">`)
	if i < 0 || j < 0 || k < 0 || i > j || k < j {
		t.Errorf("ordre recherche / plus de filtres / niveau : %d %d %d", i, j, k)
	}
	if strings.Contains(corps, `class="logs-plus" open`) {
		t.Error("« Plus de filtres » ouvert sans filtre précis")
	}
	// Niveau précis : « Plus de filtres » s'ouvre.
	if _, corps, _ = b.get(c, "/logs?periode=1h&level=info"); !strings.Contains(corps, `class="logs-plus" open`) {
		t.Error("niveau précis : « Plus de filtres » fermé")
	}
	// Vue « Messages regroupés » : pas de menu Affichage, réglages gardés.
	_, corps, _ = b.get(c, "/logs?periode=1h&vue=groupes&limite=100&replier=non")
	if strings.Contains(corps, `logs-affichage`) || !strings.Contains(corps, `<input type="hidden" name="limite" value="100">`) || !strings.Contains(corps, `<input type="hidden" name="replier" value="non">`) {
		t.Error("vue groupes : réglages d'affichage perdus ou menu en trop")
	}
}
