// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Machines exclues d'une règle (SPEC § 202) : liste nettoyée, refus,
// audit, et effet sur le moteur (l'alerte de la machine exclue se ferme,
// celle de l'autre reste ; plus rien quand la liste est vidée).
func TestSaufMachines(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)

	// Liste : espaces, doublons et lignes vides retirés, triée.
	l, err := NettoyerSauf([]string{" pve2 ", "", "pbs", "pve2", "192.168.1.5:9100"})
	if err != nil || strings.Join(l, ",") != "192.168.1.5:9100,pbs,pve2" {
		t.Fatalf("nettoyage : %v %v", l, err)
	}
	for _, mauvais := range [][]string{{"a b"}, {"a\nb"}, {strings.Repeat("x", 201)}, {"groupe:"}, {"site:../x"}} {
		if _, err := NettoyerSauf(mauvais); err == nil {
			t.Errorf("accepté : %q", mauvais)
		}
	}
	trop := make([]string, SaufMaxParRegle+1)
	for i := range trop {
		trop[i] = "m" + strings.Repeat("x", i%50) + string(rune('a'+i%26)) + time.Duration(i).String()
	}
	if _, err := NettoyerSauf(trop); err == nil {
		t.Error("liste trop longue acceptée")
	}
	if ReglerSauf(ctx, db, "../x", []string{"pbs"}, "test", t0) == nil {
		t.Error("nom de règle invalide accepté")
	}

	r := Regle{Nom: "DisquePlein", Expr: `disque > 90`, Gravite: Avertissement, Intervalle: Duree(time.Minute), Active: true}
	if _, err := Enregistrer(ctx, db, []Regle{r}, "test", t0); err != nil {
		t.Fatal(err)
	}
	for _, inst := range []string{"pbs", "pve1"} {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "disque", "instance", inst),
			t0, t0.Add(20*time.Minute), 30*time.Second, func(time.Time) float64 { return 95 })
	}
	horloge := t0.Add(5 * time.Minute)
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: &recepteurTest{}, Maintenant: func() time.Time { return horloge }})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	enCours := func() string {
		var out []string
		for _, a := range m.EnCours() {
			out = append(out, a.Etiquettes.Get("instance"))
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	m.EvaluerTout(ctx, horloge)
	if got := enCours(); got != "pbs,pve1" {
		t.Fatalf("avant exclusion : %q", got)
	}

	// pbs exclue : son alerte se ferme au tour suivant, pve1 reste.
	if err := ReglerSauf(ctx, db, "DisquePlein", []string{"pbs"}, "web:admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := m.Recharger(ctx); err != nil {
		t.Fatal(err)
	}
	horloge = horloge.Add(time.Minute)
	m.EvaluerTout(ctx, horloge)
	if got := enCours(); got != "pve1" {
		t.Errorf("pbs exclue : en cours %q, attendu pve1", got)
	}
	if s, _ := LireSauf(ctx, db); strings.Join(s["DisquePlein"], ",") != "pbs" {
		t.Errorf("liste lue : %v", s)
	}

	// Même liste : pas de nouvelle ligne d'audit. Liste vidée : pbs revient.
	if err := ReglerSauf(ctx, db, "DisquePlein", []string{"pbs "}, "web:admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := ReglerSauf(ctx, db, "DisquePlein", nil, "web:admin", t0); err != nil {
		t.Fatal(err)
	}
	if s, _ := LireSauf(ctx, db); len(s) != 0 {
		t.Errorf("liste vidée : %v", s)
	}
	if err := m.Recharger(ctx); err != nil {
		t.Fatal(err)
	}
	horloge = horloge.Add(time.Minute)
	m.EvaluerTout(ctx, horloge)
	if got := enCours(); got != "pbs,pve1" {
		t.Errorf("liste vidée : en cours %q", got)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'regle_sauf' AND objet = 'DisquePlein'`).Scan(&n)
	if n != 2 {
		t.Errorf("audit : %d lignes, 2 attendues", n)
	}
}

// Exclusion d'un groupe ou d'un site (SPEC § 202) : suit le parc. Une
// machine ajoutée plus tard au groupe est exclue aussi ; une machine qui
// sort du groupe est de nouveau surveillée.
func TestSaufGroupeSite(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "DisquePlein", Expr: `disque > 90`, Gravite: Avertissement,
		Intervalle: Duree(time.Minute), Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	machine := func(nom, site, groupe string) {
		if _, err := db.Exec(`INSERT INTO machines(nom, statut, site, groupe, cree_le) VALUES (?, 'approuvee', ?, ?, 1)
			ON CONFLICT(nom) DO UPDATE SET site = excluded.site, groupe = excluded.groupe`, nom, site, groupe); err != nil {
			t.Fatal(err)
		}
	}
	machine("pbs", "lyon", "sauvegarde")
	machine("pve1", "lyon", "")
	machine("web1", "paris", "")
	for _, inst := range []string{"pbs", "pve1", "web1", "pbs2"} {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "disque", "instance", inst),
			t0, t0.Add(20*time.Minute), 30*time.Second, func(time.Time) float64 { return 95 })
	}
	if err := ReglerSauf(ctx, db, "DisquePlein", []string{"groupe:sauvegarde", "site:paris"}, "web:admin", t0); err != nil {
		t.Fatal(err)
	}
	horloge := t0.Add(5 * time.Minute)
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: &recepteurTest{}, Maintenant: func() time.Time { return horloge }})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	enCours := func() string {
		var out []string
		for _, a := range m.EnCours() {
			out = append(out, a.Etiquettes.Get("instance"))
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	tour := func() {
		m.chargerCibles(ctx) // ce que fait la boucle toutes les 10 s
		horloge = horloge.Add(time.Minute)
		m.EvaluerTout(ctx, horloge)
	}
	tour()
	// pbs (groupe exclu) et web1 (site exclu) : rien ; pbs2 pas encore au parc.
	if got := enCours(); got != "pbs2,pve1" {
		t.Fatalf("groupe et site exclus : en cours %q, attendu pbs2,pve1", got)
	}
	// pbs2 rejoint le groupe : exclue sans toucher à la liste ; pbs en sort.
	machine("pbs2", "lyon", "sauvegarde")
	machine("pbs", "lyon", "")
	tour()
	if got := enCours(); got != "pbs,pve1" {
		t.Errorf("après changement de groupe : en cours %q, attendu pbs,pve1", got)
	}
	// Sans exclusion de groupe ni de site : la table n'est plus lue.
	if err := ReglerSauf(ctx, db, "DisquePlein", []string{"pve1"}, "web:admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := m.Recharger(ctx); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	vide := m.cibles == nil
	m.mu.Unlock()
	if !vide {
		t.Error("sites et groupes encore chargés sans exclusion de groupe")
	}
}
