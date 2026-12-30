// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// Règles sans mesure (SPEC § 276) : page Règles et « À regarder ».
func TestReglesSansMesure(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := b.h.maintenant()
	app := db.Appender(context.Background())
	for h := 100; h >= 0; h-- {
		ts := m.Add(-time.Duration(h) * time.Hour).UnixMilli()
		_, _ = app.Append(0, labels.FromStrings("__name__", "vue", "instance", "web1"), ts, 1)
		if h > 60 {
			_, _ = app.Append(0, labels.FromStrings("__name__", "perdue", "instance", "web1"), ts, 1)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	regle := func(nom, expr, origine string) alertes.Regle {
		return alertes.Regle{Nom: nom, Groupe: "perso", Expr: expr, Gravite: alertes.Critique, Active: true, Origine: origine,
			Intervalle: alertes.Duree(time.Minute)}
	}
	for _, r := range []alertes.Regle{regle("RegleQuiVoit", "vue > 1", "interface"), regle("ReglePerdue", "perdue > 1", "mirador"),
		regle("RegleMalEcrite", "vuee > 1", "interface"), regle("RegleFournieInutile", "idrac > 1", "mirador")} {
		if _, err := alertes.Enregistrer(t.Context(), b.c.db, []alertes.Regle{r}, "test", m); err != nil {
			t.Fatal(err)
		}
	}
	b.c.opt.Alertes, err = alertes.Nouveau(t.Context(), alertes.Options{DB: b.c.db, Donnees: db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/rules")
	for _, x := range []string{"sans mesure depuis 2 j</span>", `title="perdue"`, "Sans mesure <b>2</b>",
		`<span class="pastille attention">aucune mesure en 7 jours`, `<span class="pastille">aucune mesure en 7 jours`, "À regarder"} {
		if !strings.Contains(corps, x) {
			t.Errorf("page Règles : %q absent", x)
		}
	}
	// Règle à soi et règle fournie : deux groupes « Perso », chacun avec la
	// sienne (SPEC § 564).
	if n := strings.Count(corps, "1 règle sans mesure</span>"); n != 2 {
		t.Errorf("groupes avec une règle sans mesure : %d, attendu 2", n)
	}
	_, corps, _ = b.get(cl, "/rules?f=mesure")
	if !strings.Contains(corps, "ReglePerdue") || !strings.Contains(corps, "RegleMalEcrite") ||
		strings.Contains(corps, "RegleQuiVoit") || strings.Contains(corps, "RegleFournieInutile") {
		t.Error("filtre « Sans mesure »")
	}
	_, corps, _ = b.get(cl, "/")
	if !strings.Contains(corps, "<b>1 règle d'alerte sans mesure</b>") || !strings.Contains(corps, `href="/rules?f=mesure"`) {
		t.Error("« À regarder » : règle perdue absente")
	}
}
