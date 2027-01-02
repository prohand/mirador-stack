// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"testing"
	"time"

	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// Une adresse bloquée : depuis quand, et l'alerte se ferme (SPEC § 609).
func TestBlocagesPourAlertes(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := t.Context(), b.h.maintenant()
	r := blocageDefaut()
	// Liste coupée : rien n'est bloqué.
	r.Ajouts = []AjoutBlocage{{IP: "198.51.100.9", Jusqu: m.Add(unJour).Unix(), Par: "test", Depuis: m.Add(-time.Hour).Unix()}}
	ecrire := func() {
		t.Helper()
		if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
			t.Fatal(err)
		}
	}
	ecrire()
	if _, oui := b.c.Blocages(ctx, m)("198.51.100.9"); oui {
		t.Error("liste coupée : adresse dite bloquée")
	}
	r.Actif = true
	// Bloquée avant la mise à jour : début inconnu. Terminée : plus bloquée.
	r.Ajouts = append(r.Ajouts, AjoutBlocage{IP: "198.51.100.10", Jusqu: m.Add(unJour).Unix(), Par: "test"},
		AjoutBlocage{IP: "198.51.100.11", Jusqu: m.Add(-time.Minute).Unix(), Par: "test", Depuis: m.Add(-unJour).Unix()})
	r.Plages = []AjoutBlocage{{IP: "203.0.113.0/24", Jusqu: m.Add(unJour).Unix(), Par: "test", Depuis: m.Add(-2 * time.Hour).Unix()}}
	ecrire()
	bloquee := b.c.Blocages(ctx, m)
	for ip, veut := range map[string]time.Duration{"198.51.100.9": time.Hour, "::ffff:198.51.100.9": time.Hour, "203.0.113.50": 2 * time.Hour,
		"198.51.100.10": 0, "198.51.100.11": 0, "198.51.100.12": 0, "-": 0, "198.51.100.0/24": 0} {
		x, oui := bloquee(ip)
		if oui != (veut > 0) || oui && x.Depuis.Unix() != m.Add(-veut).Unix() || x.Crowdsec {
			t.Errorf("%s : %+v %v", ip, x, oui)
		}
	}
	// Prolongé : toujours le même blocage.
	if err := r.bloquer(&r.Ajouts, "198.51.100.9", "test", "30", m, maxAjoutsBlocage); err != nil {
		t.Fatal(err)
	}
	if err := r.bloquer(&r.Ajouts, "198.51.100.11", "test", "auto", m, maxAjoutsBlocage); err != nil {
		t.Fatal(err)
	}
	for _, a := range r.Ajouts {
		if a.IP == "198.51.100.9" && a.Depuis != m.Add(-time.Hour).Unix() || a.IP == "198.51.100.11" && a.Depuis != m.Unix() {
			t.Errorf("%s : depuis %d", a.IP, a.Depuis)
		}
	}
}

// Sans confirmation : le début est la première fois où la liste la publie.
func TestSuivreAuto(t *testing.T) {
	var k cacheBlocage
	t0 := time.Unix(1_800_000_000, 0)
	r := ReglageBlocage{Ajouts: []AjoutBlocage{{IP: "198.51.100.1", Jusqu: t0.Add(unJour).Unix()}}}
	k.suivreAuto(r, listeCalculee{Publiees: []string{"198.51.100.1", "198.51.100.2"}}, t0)
	k.suivreAuto(r, listeCalculee{Publiees: []string{"198.51.100.2", "198.51.100.3"}}, t0.Add(time.Hour))
	k.suivreAuto(r, listeCalculee{Publiees: []string{"198.51.100.2", "198.51.100.3"}}, t0.Add(2*time.Hour))
	if len(k.auto) != 2 || k.auto["198.51.100.2"] != 0 || k.auto["198.51.100.3"] != t0.Add(time.Hour).Unix() {
		t.Errorf("%v", k.auto)
	}
}

// Un clic sur « Bloquer » ferme l'alerte tout de suite ; celle d'une autre
// adresse et une autre règle restent.
func TestBloquerFermeAlerte(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx, m := t.Context(), b.h.maintenant()
	r := blocageDefaut()
	r.Actif = true
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	var regles []alertes.Regle
	for _, x := range alertes.ReglesMirador() {
		if x.Nom == "AttaquesWeb" || x.Nom == "WindowsConnexionsRatees" || x.Nom == "BlocageInefficace" {
			regles = append(regles, x)
		}
	}
	if len(regles) != 3 {
		t.Fatalf("%d règles", len(regles))
	}
	if _, err := alertes.Enregistrer(ctx, b.db, regles, "test", m); err != nil {
		t.Fatal(err)
	}
	poser := func(regle, ip string) int64 {
		le := m.Add(-10 * time.Minute).UnixMilli()
		x, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, 'info', 'active', ?, ?)`,
			regle, `{"alertname":"`+regle+`","instance":"web1","adresse":"`+ip+`","severity":"info"}`, le, le)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := x.LastInsertId()
		return id
	}
	fermees := []int64{poser("AttaquesWeb", "45.1.1.1"), poser("WindowsConnexionsRatees", "45.1.1.1")}
	restent := []int64{poser("AttaquesWeb", "45.1.1.2"), poser("BlocageInefficace", "45.1.1.1")}
	vides, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vides.Close() })
	if b.c.opt.Alertes, err = alertes.Nouveau(ctx, alertes.Options{DB: b.db, Donnees: vides, Maintenant: b.h.maintenant}); err != nil {
		t.Fatal(err)
	}
	b.post(c, "/blocked-flows/block", url.Values{"csrf": {b.csrf(c, "/blocked-flows?vue=blocage")}, "action": {"ajouter"}, "ip": {"45.1.1.1"}})
	for _, id := range fermees {
		if a := relireAlerte(t, b, id); a.Etat != alertes.Resolue {
			t.Errorf("%s : %s après le blocage", a.Regle, a.Etat)
		}
	}
	for _, id := range restent {
		if a := relireAlerte(t, b, id); a.Etat != alertes.Active {
			t.Errorf("%s de %s fermée", a.Regle, a.Etiquettes.Get("adresse"))
		}
	}
}
