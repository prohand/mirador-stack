// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/changements"
)

// bancEvenements : deux alertes d'un événement passé et une vraie panne, sur
// la même machine (un seul incident).
func bancEvenements(t *testing.T) (b *banc, ids map[string]int64) {
	t.Helper()
	ctx := context.Background()
	b = nouveauBanc(t)
	m := b.h.maintenant()
	regles := []alertes.Regle{{Nom: "ServiceEnEchec", Expr: `node_systemd_unit_state == 1`, Gravite: alertes.Avertissement, Active: true}}
	for _, r := range alertes.ReglesMirador() {
		if r.Nom == "CompteModifie" || r.Nom == "FichierSensibleModifie" {
			regles = append(regles, r)
		}
	}
	if _, err := alertes.Enregistrer(ctx, b.db, regles, "test", m); err != nil {
		t.Fatal(err)
	}
	ids = map[string]int64{}
	for regle, detail := range map[string]string{"CompteModifie": "Compte créé : lea", "FichierSensibleModifie": "Fichier modifié : /etc/sudoers", "ServiceEnEchec": ""} {
		if typ := reglesChangement[regle]; typ != "" {
			if _, err := b.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, ?, ?)`, m.Add(-2*time.Hour).Unix(), typ, detail); err != nil {
				t.Fatal(err)
			}
		}
		le := m.Add(-2 * time.Hour).UnixMilli()
		r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, 'warning', 'active', ?, ?)`,
			regle, `{"alertname":"`+regle+`","instance":"web1","detail":"`+detail+`","severity":"warning"}`, le, le)
		if err != nil {
			t.Fatal(err)
		}
		ids[regle], _ = r.LastInsertId()
	}
	vides, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vides.Close() })
	if b.c.opt.Alertes, err = alertes.Nouveau(ctx, alertes.Options{DB: b.db, Donnees: vides, Maintenant: b.h.maintenant}); err != nil {
		t.Fatal(err)
	}
	return b, ids
}

func relireAlerte(t *testing.T, b *banc, id int64) alertes.Alerte {
	t.Helper()
	a, err := alertes.LireAlerte(context.Background(), b.db, id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// « C'est moi » (SPEC § 606) : un clic ferme l'alerte et garde le nom ; une
// panne n'a pas le bouton, et l'envoi forcé est refusé.
func TestCestMoiEvenement(t *testing.T) {
	b, ids := bancEvenements(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(regle string) string { return "/alerts/" + strconv.FormatInt(ids[regle], 10) }
	_, corps, _ := b.get(c, page("CompteModifie"))
	for _, x := range []string{`value="reconnu"`, "Fin prévue", "Se ferme seule"} {
		if !strings.Contains(corps, x) {
			t.Errorf("page de l'alerte : %q absent", x)
		}
	}
	if strings.Contains(corps, "Prochain contrôle") {
		t.Error("« Prochain contrôle » encore là")
	}
	if _, liste, _ := b.get(c, "/alerts"); strings.Count(liste, `value="reconnu"`) != 2 || strings.Count(liste, "Se ferme seule") != 2 || strings.Count(liste, "prochain contrôle dans") != 1 {
		t.Error("page Alertes : bouton ou fin prévue absents")
	}
	if _, corps, _ := b.get(c, page("ServiceEnEchec")); strings.Contains(corps, `value="reconnu"`) || !strings.Contains(corps, "Prochain contrôle") {
		t.Error("une panne ne se ferme pas d'un clic")
	}
	b.post(c, page("ServiceEnEchec"), url.Values{"csrf": {b.csrf(c, "/alerts")}, "action": {"reconnu"}})
	if a := relireAlerte(t, b, ids["ServiceEnEchec"]); a.Etat != alertes.Active || a.AcquitteePar != "" {
		t.Fatalf("panne fermée à la main : %+v", a)
	}

	b.post(c, page("CompteModifie"), url.Values{"csrf": {b.csrf(c, "/alerts")}, "action": {"reconnu"}})
	if a := relireAlerte(t, b, ids["CompteModifie"]); a.Etat != alertes.Resolue || !strings.HasSuffix(a.AcquitteePar, "admin") || a.Commentaire != "C'est moi" {
		t.Fatalf("alerte pas fermée : %q %q %q", a.Etat, a.AcquitteePar, a.Commentaire)
	}
	if n := len(b.c.opt.Alertes.EnCours()); n != 2 {
		t.Errorf("en cours : %d", n)
	}
	l, err := changements.AAlerter(context.Background(), b.db, changements.Compte, b.h.maintenant(), 10)
	if err != nil || len(l) != 0 {
		t.Errorf("changement pas reconnu : %v %v", l, err)
	}
	if _, corps, _ := b.get(c, page("CompteModifie")); strings.Contains(corps, `value="reconnu"`) {
		t.Error("bouton encore là sur une alerte fermée")
	}
}

// « Clore » ferme les alertes d'un événement passé, jamais celle d'une panne.
func TestCloreFermeEvenements(t *testing.T) {
	b, ids := bancEvenements(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	inc := b.c.incidentPar(context.Background(), ids["CompteModifie"], b.h.maintenant())
	if inc == nil || len(inc.Alertes) != 3 {
		t.Fatalf("un incident de 3 alertes attendu : %+v", inc)
	}
	page := "/incidents/" + strconv.FormatInt(inc.ID, 10)
	_, corps, _ := b.get(c, page)
	if !strings.Contains(corps, "ferme aussi 2 alertes d'un événement passé") || !strings.Contains(strings.ReplaceAll(corps, "&#39;", "'"), `name="vu"`) {
		t.Error("« Clore » ne dit pas ce qu'il ferme")
	}
	b.post(c, page, url.Values{"csrf": {b.csrf(c, page)}, "action": {"encours"}})
	if n := len(b.c.opt.Alertes.EnCours()); n != 3 {
		t.Fatalf("« Je m'en occupe » a fermé une alerte : %d", n)
	}
	b.post(c, page, url.Values{"csrf": {b.csrf(c, page)}, "action": {"clos"}})
	for regle, veut := range map[string]string{"CompteModifie": alertes.Resolue, "FichierSensibleModifie": alertes.Resolue, "ServiceEnEchec": alertes.Active} {
		if a := relireAlerte(t, b, ids[regle]); a.Etat != veut {
			t.Errorf("%s : %s, %s attendu", regle, a.Etat, veut)
		}
	}
	_, corps, _ = b.get(c, page)
	if !strings.Contains(corps, "1 alerte encore en cours") || strings.Contains(corps, "ferme aussi") {
		t.Error("message après « Clore »")
	}
}

func TestTexteSeFerme(t *testing.T) {
	loc := fuseau.Load()
	t0 := time.Date(2026, 12, 31, 20, 24, 0, 0, loc)
	for _, x := range []struct {
		fin time.Time
		l   i18n.Langue
		out string
	}{
		{t0.Add(time.Hour), i18n.FR, "Se ferme seule aujourd'hui vers 21:24"},
		{t0.Add(24 * time.Hour), i18n.FR, "Se ferme seule demain vers 20:24"},
		{t0.Add(24 * time.Hour), i18n.EN, "Closes by itself tomorrow around 20:24"},
	} {
		if s := texteSeFerme(x.l, x.fin, t0); s != x.out {
			t.Errorf("%q, %q attendu", s, x.out)
		}
	}
}
