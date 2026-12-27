// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

const exprAgentMuetAvant = `min by (instance) (lag(node_uname_info[1d])) > 60`

// Machine muette plus de 24 h (SPEC § 45) : l'ancienne règle se ferme
// seule, la règle corrigée reste vraie, avec les mêmes étiquettes ; une
// machine qui répond ne déclenche rien.
func TestAgentMuetAuDelaDe24h(t *testing.T) {
	ctx := context.Background()
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-72 * time.Hour)
	fin := t0.Add(71 * time.Hour)
	derniere := t0.Add(time.Hour) // « a » se tait ici ; « b » répond jusqu'au bout
	uname := func(m string) labels.Labels { return labels.FromStrings("__name__", "node_uname_info", "instance", m) }
	recue := func(m string) labels.Labels {
		return labels.FromStrings("__name__", MetriqueDerniereReception, "instance", m, "job", "mirador")
	}
	// Points écrits dans l'ordre du temps (la base refuse les retours en arrière).
	app := donnees.Appender(ctx)
	for ts := t0; !ts.After(fin); ts = ts.Add(30 * time.Second) {
		ms := ts.UnixMilli()
		if !ts.After(derniere) {
			_, _ = app.Append(0, uname("a"), ms, 1)
		}
		_, _ = app.Append(0, uname("b"), ms, 1)
		if ts.Second() == 0 { // série interne : une fois par minute
			_, _ = app.Append(0, recue("a"), ms, float64(min(ts.Unix(), derniere.Unix())))
			// Pire cas pour « b » : la valeur a presque une minute de retard.
			_, _ = app.Append(0, recue("b"), ms, float64(ts.Add(-59*time.Second).Unix()))
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: baseTest(t), Donnees: donnees})
	if err != nil {
		t.Fatal(err)
	}
	corrigee, _, ok := corrigerExpr(exprAgentMuetAvant)
	if !ok {
		t.Fatal("AgentMuet non reconnue")
	}
	for _, apres := range []time.Duration{2 * time.Minute, 30 * time.Minute, 23 * time.Hour, 23*time.Hour + 30*time.Minute,
		24*time.Hour - time.Minute, 24 * time.Hour, 24*time.Hour + time.Minute, 25 * time.Hour, 48 * time.Hour, 70 * time.Hour} {
		res, err := m.requete(ctx, corrigee, derniere.Add(apres))
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || res[0].etq.String() != `{instance="a"}` {
			t.Fatalf("%v après la dernière donnée : %+v", apres, res)
		}
		// Valeur : secondes depuis la dernière donnée (à 30 s près).
		if d := res[0].valeur - apres.Seconds(); d < -1 || d > 31 {
			t.Errorf("%v : valeur %v", apres, res[0].valeur)
		}
	}
	// L'ancienne expression, elle, ne voit plus rien après 24 h (le défaut).
	if res, err := m.requete(ctx, exprAgentMuetAvant, derniere.Add(25*time.Hour)); err != nil || len(res) != 0 {
		t.Fatalf("ancienne expression : %+v %v", res, err)
	}
}

func TestCorrigerRegles(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	maintenant := time.Now()
	r := func(nom, expr string) Regle {
		return Regle{Nom: nom, Groupe: "hote", Intervalle: Duree(30 * time.Second), Expr: expr, Gravite: Critique,
			Active: true, Origine: "vmalert:system.yml"}
	}
	if _, err := Enregistrer(ctx, db, []Regle{
		r("AgentMuet", "min by (instance)\n  (lag(node_uname_info[1d])) >  60"), // espaces différents : reconnue
		r("AutreMuet", "min by (instance) (lag(node_uname_info[1d])) > 120"),    // changée par l'utilisateur : intacte
		r("MiseAJourAgentEchouee", "mirador_machine_maj_echec == 1"),            // sans durée : 30 min ajoutées (§ 61)
		func() Regle {
			x := r("MajPerso", "mirador_machine_maj_echec == 1")
			x.Pour = Duree(5 * time.Minute)
			return x
		}(), // durée choisie : intacte
	}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, maintenant); err != nil || n != 2 {
		t.Fatalf("1re fois : %d, %v", n, err)
	}
	if n, err := CorrigerRegles(ctx, db, maintenant); err != nil || n != 0 {
		t.Fatalf("2e fois : %d, %v", n, err)
	}
	regles, err := ListerRegles(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range regles {
		switch x.Nom {
		case "AgentMuet":
			if !strings.Contains(x.Expr, MetriqueDerniereReception) || !strings.Contains(x.Note, "§ 45") {
				t.Errorf("AgentMuet : %q (%q)", x.Expr, x.Note)
			}
			if _, err := x.Valider(); err != nil {
				t.Error(err)
			}
		case "MiseAJourAgentEchouee":
			if x.Pour != Duree(30*time.Minute) || !strings.Contains(x.Note, "§ 61") {
				t.Errorf("MiseAJourAgentEchouee : pendant %v (%q)", x.Pour, x.Note)
			}
		case "MajPerso":
			if x.Pour != Duree(5*time.Minute) {
				t.Errorf("durée choisie par l'utilisateur modifiée : %v", x.Pour)
			}
		case "AutreMuet":
			if strings.Contains(x.Expr, MetriqueDerniereReception) {
				t.Errorf("AutreMuet modifiée : %q", x.Expr)
			}
		}
	}
	var qui string
	if err := db.QueryRowContext(ctx, `SELECT modifie_par FROM regles WHERE nom = 'AgentMuet'`).Scan(&qui); err != nil || qui != "mirador" {
		t.Errorf("modifiée par %q, %v", qui, err)
	}
}

// Coût de la règle corrigée comparé à l'ancienne : 20 machines, 24 h de
// node_uname_info (30 s) et de la série interne (1 min).
func BenchmarkAgentMuet(b *testing.B) {
	ctx := context.Background()
	donnees := tsdbTest(b)
	t0 := time.Now().Truncate(time.Minute).Add(-24 * time.Hour)
	app := donnees.Appender(ctx)
	for ts := t0; ts.Before(t0.Add(24 * time.Hour)); ts = ts.Add(30 * time.Second) {
		for i := range 20 {
			nom := string(rune('a' + i))
			_, _ = app.Append(0, labels.FromStrings("__name__", "node_uname_info", "instance", nom), ts.UnixMilli(), 1)
			if ts.Second() == 0 {
				_, _ = app.Append(0, labels.FromStrings("__name__", MetriqueDerniereReception, "instance", nom, "job", "mirador"),
					ts.UnixMilli(), float64(ts.Unix()))
			}
			// Rythme annoncé (SPEC § 245) : la moitié des machines à jour.
			if i%2 == 0 {
				_, _ = app.Append(0, labels.FromStrings("__name__", MetriqueIntervalleAgent, "instance", nom), ts.UnixMilli(), 30)
			}
		}
	}
	if err := app.Commit(); err != nil {
		b.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: baseTest(b), Donnees: donnees})
	if err != nil {
		b.Fatal(err)
	}
	for _, c := range []struct{ nom, expr string }{{"avant", exprAgentMuetAvant}, {"45", exprAgentMuet45}, {"245", ExprAgentMuet}} {
		b.Run(c.nom, func(b *testing.B) {
			for b.Loop() {
				if _, err := m.requete(ctx, c.expr, t0.Add(24*time.Hour)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// « Services » renommés « Applications » (SPEC § 65) : règle déjà en base
// passée sous le nouveau nom, réglages gardés, textes d'origine remplacés ;
// PoserDefauts ne la pose pas une seconde fois.
func TestRenommerRegles(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	maintenant := time.Now()
	ancienne := Regle{Nom: "ServiceEnPanne", Groupe: "services", Expr: `max by (service) (mirador_service_etat) == 2`,
		Pour: Duree(5 * time.Minute), Gravite: Critique, Active: true, Origine: "mirador",
		Resume: reglesRenommees[0].resumeAvant, Description: "texte changé par l'utilisateur"}
	if _, err := Enregistrer(ctx, db, []Regle{ancienne}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	if n, err := RenommerRegles(ctx, db, maintenant); err != nil || n != 1 {
		t.Fatalf("renommage : %d %v", n, err)
	}
	if n, _ := RenommerRegles(ctx, db, maintenant); n != 0 {
		t.Fatalf("2e passage : %d", n)
	}
	if _, err := PoserDefauts(ctx, db, maintenant); err != nil {
		t.Fatal(err)
	}
	regles, _ := ListerRegles(ctx, db)
	trouvees := map[string]Regle{}
	for _, r := range regles {
		trouvees[r.Nom] = r
	}
	if _, ok := trouvees["ServiceEnPanne"]; ok {
		t.Error("ancienne règle encore là")
	}
	r := trouvees["ApplicationEnPanne"]
	if r.Pour != Duree(5*time.Minute) || r.Resume != "Application {{ $labels.service }} en panne" ||
		r.Description != "texte changé par l'utilisateur" || !strings.Contains(r.Note, "§ 65") {
		t.Errorf("règle renommée : %+v", r)
	}
	if _, ok := trouvees["ApplicationDegradee"]; !ok {
		t.Error("ApplicationDegradee non posée (installation sans l'ancienne règle)")
	}
	// Règle supprimée par l'utilisateur sous son ancien nom : ne revient
	// pas sous le nouveau.
	db2 := baseTest(t)
	if _, err := PoserDefauts(ctx, db2, maintenant); err != nil {
		t.Fatal(err)
	}
	_ = Supprimer(ctx, db2, "ApplicationDegradee", "test", maintenant)
	_, _ = db2.ExecContext(ctx, `UPDATE reglages SET valeur = replace(valeur, '"ApplicationDegradee"', '"ServiceDegrade"') WHERE cle = ?`, cleDefautsPoses)
	if n, _ := PoserDefauts(ctx, db2, maintenant); n != 0 {
		t.Errorf("règle supprimée reposée : %d", n)
	}
}

// Revue du 28/11 (H1) : les règles Proxmox par défaut déjà en base (forme
// d'avant) reçoivent la forme robuste aux doublons, au démarrage.
func TestCorrectionProxmoxDoublons(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	maintenant := time.Unix(1_800_000_000, 0)
	var anciennes []Regle
	for _, r := range ReglesMirador() {
		// ProxmoxReplicationEnEchec (SPEC § 408) est née avec la forme robuste.
		if r.Nom != "ProxmoxReplicationEnEchec" && strings.Contains(r.Expr, infoInviteUnique) {
			r.Expr = strings.Replace(r.Expr, infoInviteUnique, "mirador_pve_invite_info", 1)
			anciennes = append(anciennes, r)
		}
	}
	if len(anciennes) != 2 {
		t.Fatalf("%d règle(s) Proxmox trouvée(s), 2 attendues", len(anciennes))
	}
	if _, err := Enregistrer(ctx, db, anciennes, "mirador", maintenant); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, maintenant); err != nil || n != 2 {
		t.Fatalf("corrigées : %d, %v", n, err)
	}
	rs, _ := ListerRegles(ctx, db)
	for _, r := range rs {
		if !strings.Contains(r.Expr, infoInviteUnique) || !strings.Contains(r.Note, "revue du 28/11") {
			t.Errorf("%s pas corrigée : %s", r.Nom, r.Expr)
		}
	}
}

// TraficWebSilence (retour du 15/12, SPEC § 223) : règle de la 0.9.0
// corrigée au démarrage (expression, attente de 15 min, textes) ; un texte
// ou une expression modifiés par l'utilisateur ne sont pas touchés.
func TestCorrectionTraficWebSilence(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	maintenant := time.Now()
	r := func(nom, expr, descr string) Regle {
		return Regle{Nom: nom, Groupe: "web", Intervalle: Duree(5 * time.Minute), Expr: expr, Gravite: Avertissement,
			Active: true, Resume: resumeTraficWebSilence090, Description: descr}
	}
	if _, err := Enregistrer(ctx, db, []Regle{
		r("TraficWebSilence", exprTraficWebSilence090, descrTraficWebSilence090),
	}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, maintenant); err != nil || n != 1 {
		t.Fatalf("1re fois : %d, %v", n, err)
	}
	if n, err := CorrigerRegles(ctx, db, maintenant); err != nil || n != 0 {
		t.Fatalf("2e fois : %d, %v", n, err)
	}
	regles, _ := ListerRegles(ctx, db)
	x := regles[0]
	if x.Expr != exprTraficWebSilence || x.Pour != Duree(15*time.Minute) || x.Resume != resumeTraficWebSilence ||
		x.Description != descrTraficWebSilence || !strings.Contains(x.Note, "15/12") {
		t.Fatalf("règle corrigée : %+v", x)
	}
	if _, err := x.Valider(); err != nil {
		t.Fatal(err)
	}
	// Nombre de requêtes arrondi (avant : « 21.72 requêtes »).
	tp, err := compilerModele(x.Description)
	if err != nil {
		t.Fatal(err)
	}
	if txt := remplir(tp, x.Description, map[string]string{"site": "s"}, 21.72); !strings.HasPrefix(txt, "Hier à la même heure : 22 requêtes en 15 min") {
		t.Errorf("description : %q", txt)
	}

	// Description changée par l'utilisateur : gardée ; expression et
	// attente corrigées quand même.
	db2 := baseTest(t)
	if _, err := Enregistrer(ctx, db2, []Regle{r("TraficWebSilence", exprTraficWebSilence090, "ma description")}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	if _, err := CorrigerRegles(ctx, db2, maintenant); err != nil {
		t.Fatal(err)
	}
	regles, _ = ListerRegles(ctx, db2)
	if y := regles[0]; y.Description != "ma description" || y.Expr != exprTraficWebSilence || y.Resume != resumeTraficWebSilence {
		t.Errorf("description de l'utilisateur : %+v", y)
	}
	// Expression changée par l'utilisateur : rien d'autre que les textes
	// d'origine ne bouge (pas d'attente ajoutée).
	db3 := baseTest(t)
	perso := strings.Replace(exprTraficWebSilence090, "> 15", "> 50", 1)
	if _, err := Enregistrer(ctx, db3, []Regle{r("TraficWebSilence", perso, descrTraficWebSilence090)}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	if _, err := CorrigerRegles(ctx, db3, maintenant); err != nil {
		t.Fatal(err)
	}
	regles, _ = ListerRegles(ctx, db3)
	if z := regles[0]; z.Expr != perso || z.Pour != 0 || z.Resume != resumeTraficWebSilence090 || z.Description != descrTraficWebSilence090 {
		t.Errorf("expression de l'utilisateur : %+v", z)
	}
}

// SPEC § 239 : résumé d'OomKiller corrigé s'il n'a pas été changé ; un
// résumé de l'utilisateur est gardé.
func TestCorrectionOomKiller(t *testing.T) {
	ctx := context.Background()
	maintenant := time.Now()
	for _, x := range []struct{ resume, attendu string }{
		{resumeOomKiller0160, resumeOomKiller},
		{"mon texte", "mon texte"},
	} {
		db := baseTest(t)
		if _, err := Enregistrer(ctx, db, []Regle{{Nom: "OomKiller", Groupe: "hote", Intervalle: Duree(30 * time.Second),
			Expr: exprOomKiller, Gravite: Critique, Active: true, Resume: x.resume, Description: descrOomKiller}}, "test", maintenant); err != nil {
			t.Fatal(err)
		}
		if _, err := CorrigerRegles(ctx, db, maintenant); err != nil {
			t.Fatal(err)
		}
		regles, _ := ListerRegles(ctx, db)
		if regles[0].Resume != x.attendu {
			t.Errorf("résumé : %q, attendu %q", regles[0].Resume, x.attendu)
		}
	}
	tp, _ := compilerModele(resumeOomKiller)
	if txt := remplir(tp, resumeOomKiller, map[string]string{"instance": "proxybackup"}, 1.315); txt != "Le noyau a tué 1 processus par manque de mémoire sur proxybackup" {
		t.Errorf("texte : %q", txt)
	}
}

// SPEC § 461 : la règle posée avant le 28/12 est corrigée une fois.
func TestCorrectionTraficWebSilence461(t *testing.T) {
	ctx, db, t0 := context.Background(), baseTest(t), time.Now()
	r := Regle{Nom: "TraficWebSilence", Groupe: "web", Intervalle: Duree(5 * time.Minute), Expr: exprTraficWebSilence460, Pour: Duree(15 * time.Minute),
		Gravite: Avertissement, Active: true, Resume: resumeTraficWebSilence, Description: descrTraficWebSilence}
	if _, err := Enregistrer(ctx, db, []Regle{r}, "test", t0); err != nil {
		t.Fatal(err)
	}
	for _, attendu := range []int{1, 0} {
		if n, err := CorrigerRegles(ctx, db, t0); err != nil || n != attendu {
			t.Fatalf("corrigées : %d, attendu %d, %v", n, attendu, err)
		}
	}
	if l, _ := ListerRegles(ctx, db); l[0].Expr != exprTraficWebSilence || l[0].Pour != Duree(15*time.Minute) {
		t.Errorf("%+v", l[0])
	}
}
