// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

func TestAlertesOubliees(t *testing.T) {
	rs := []resumeAlerte{
		{ID: 1, Etat: "active", Jours: 7, Depuis: 50},
		{ID: 2, Etat: "active", Jours: 6, Depuis: 60},
		{ID: 3, Etat: "active", Jours: 30, Depuis: 10, Acquittee: true}, // jusqu'à la fin de l'alerte
		{ID: 4, Etat: "active", Jours: 30, Depuis: 10, Acquittee: true, AcquitteeJusqua: "24/12 10:00"},
		{ID: 5, Etat: "active", Jours: 30, Depuis: 10, Sourdine: "silence de admin"},
		{ID: 6, Etat: "en_attente", Jours: 30, Depuis: 10},
	}
	var ids []int64
	for _, r := range alertesOubliees(rs) {
		ids = append(ids, r.ID)
	}
	if len(ids) != 2 || ids[0] != 3 || ids[1] != 1 {
		t.Errorf("oubliées : %v", ids)
	}
	m := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for h, j := range map[int]int{0: 0, 23: 0, 24: 1, 7*24 - 1: 6, 7 * 24: 7, -5: 0} {
		if v := joursOuverte(m.Add(-time.Duration(h)*time.Hour), m); v != j {
			t.Errorf("%d h : %d jours", h, v)
		}
	}
	if joursOuverte(time.Time{}, m) != 0 {
		t.Error("sans début")
	}
}

// Alertes ouvertes depuis longtemps (SPEC § 281) : bloc de la page Alertes,
// vue d'ensemble, page de l'alerte, résumé de la semaine.
func TestAlertesLongues(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	b.machinesApprouvees(t, "pve1", "nas", "web1")
	m := b.h.maintenant()
	if _, err := alertes.Enregistrer(ctx, b.db, []alertes.Regle{{Nom: "DisqueMaison", Groupe: "perso", Expr: `node_load5 > 1`,
		Gravite: alertes.Avertissement, Active: true, Origine: "interface", Intervalle: alertes.Duree(time.Minute)}}, "test", m); err != nil {
		t.Fatal(err)
	}
	ajouter := func(machine string, jours int, par string) string {
		le := m.AddDate(0, 0, -jours).UnixMilli()
		pris := int64(0)
		if par != "" {
			pris = le
		}
		r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, acquittee_par, acquittee_le)
			VALUES ('DisqueMaison', ?, 'warning', 'active', ?, ?, ?, ?)`,
			`{"alertname":"DisqueMaison","instance":"`+machine+`","severity":"warning"}`, le, le, par, pris)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		return strconv.FormatInt(id, 10)
	}
	vieille := ajouter("pve1", 12, "")
	ajouter("nas", 21, "karim")
	recente := ajouter("web1", 2, "")
	vides, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vides.Close() })
	mo, err := alertes.Nouveau(ctx, alertes.Options{DB: b.db, Donnees: vides, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	b.c.opt.Alertes = mo
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	bloc := func(page string) string {
		_, corps, _ := b.get(cl, page)
		_, apres, ok := strings.Cut(corps, `id="longues"`)
		if !ok {
			t.Fatalf("%s : bloc absent", page)
		}
		s, _, _ := strings.Cut(apres, "</details>")
		return s
	}
	for _, page := range []string{"/alerts", "/fragments/alerts?vue=liste"} {
		s := bloc(page)
		for _, x := range []string{`<span class="pastille">2</span>`, "12 jours", "21 jours", "prise en charge par karim", "à traiter", `/rules/edit/DisqueMaison`, `/rules/except/DisqueMaison?ajouter=pve1`} {
			if !strings.Contains(s, x) {
				t.Errorf("%s : %q absent de %s", page, x, s)
			}
		}
		if strings.Contains(s, "web1") || strings.Index(s, "nas") > strings.Index(s, "pve1") {
			t.Errorf("%s : alerte récente, ou pas la plus ancienne d'abord", page)
		}
	}
	if _, p, _ := b.get(cl, "/"); !strings.Contains(p, "2 alertes ouvertes depuis 7 jours ou plus") || !strings.Contains(p, "la plus ancienne : 21 jours") {
		t.Error("vue d'ensemble : absente")
	}
	if _, p, _ := b.get(cl, "/alerts/"+vieille); !strings.Contains(p, "Ouverte depuis 12 jours.") || !strings.Contains(p, "Ne plus alerter pour pve1") {
		t.Error("page de l'alerte : conseil absent")
	}
	if _, p, _ := b.get(cl, "/alerts/"+recente); strings.Contains(p, "Ouverte depuis") {
		t.Error("alerte récente : conseil en trop")
	}
	if s := b.c.ligneResumeLongues(i18n.FR); !strings.Contains(s, "ou plus : 2 (nas · ") || !strings.Contains(s, "12 j") {
		t.Errorf("résumé : %q", s)
	}
	// Règle supprimée entre-temps : la ligne reste, sans lien mort.
	if _, err := b.db.Exec(`DELETE FROM regles WHERE nom = 'DisqueMaison'`); err != nil {
		t.Fatal(err)
	}
	if s := bloc("/alerts"); strings.Contains(s, "/rules/") {
		t.Error("lien vers une règle supprimée")
	}
}
