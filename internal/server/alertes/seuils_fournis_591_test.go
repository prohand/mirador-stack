// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// Seuils des règles fournies (SPEC § 591).
func TestSeuilsFournis(t *testing.T) {
	// Nombres qui ne sont pas un seuil à régler, avec la raison.
	sans := map[string]string{
		"BmcSanteCritique": "état, pas une mesure", "BmcCapteurEnPanne": "état, pas une mesure",
		"SudoRefuse": "deux nombres différents", "SondeEnEchec": "réglé par sonde", "AgentMuet": "suit le rythme de l'agent",
		"CertificatSyslogBientotExpire": "réglé par collecteur", "SondeCertificatBientotExpire": "réglé par sonde", "TraficWebSilence": "plusieurs nombres",
	}
	compare := regexp.MustCompile(`(?:>=|<=|>|<) (?:bool )?([0-9][0-9.e]*)`)
	vues := 0
	for _, r := range ReglesMirador() {
		s, ok := SeuilDeRegle(r)
		if _, prevu := seuilsFournis[r.Nom]; prevu {
			vues++
			if !ok || s.Valeur != s.Defaut || s.Defaut < s.Min || s.Defaut > s.Max {
				t.Errorf("%s : seuil d'origine non reconnu ou hors bornes : %+v %v", r.Nom, s, ok)
				continue
			}
			for _, v := range []float64{s.Min, s.Max, arrondi((s.Min + s.Defaut) / 2)} {
				x, err := AvecSeuil(r, v)
				if err != nil {
					t.Errorf("%s à %v : %v", r.Nom, v, err)
					continue
				}
				if _, err := x.Valider(); err != nil {
					t.Errorf("%s à %v : %v", r.Nom, v, err)
				}
				if lu, ok := SeuilDeRegle(x); !ok || lu.Valeur != v || lu.Defaut != s.Defaut {
					t.Errorf("%s : %v écrit, %v relu (%v) : %s", r.Nom, v, lu.Valeur, ok, x.Expr)
				}
				if v != s.Defaut && compare.ReplaceAllString(normaliserExpr(x.Expr), "") != compare.ReplaceAllString(normaliserExpr(r.Expr), "") {
					t.Errorf("%s : autre chose que le seuil a changé : %s", r.Nom, x.Expr)
				}
				if retour, err := AvecSeuil(x, s.Defaut); err != nil || retour.Expr != r.Expr {
					t.Errorf("%s : valeur d'origine pas rendue (%v)", r.Nom, err)
				}
			}
			for _, v := range []float64{s.Min - 1, s.Max + 1} {
				if _, err := AvecSeuil(r, v); err == nil {
					t.Errorf("%s : %v accepté, hors bornes", r.Nom, v)
				}
			}
			continue
		}
		for _, m := range compare.FindAllStringSubmatch(normaliserExpr(r.Expr), -1) {
			if m[1] != "0" && m[1] != "1" && sans[r.Nom] == "" {
				t.Errorf("%s compare à %s : l'ajouter à seuilsFournis, ou à la liste de ce test", r.Nom, m[1])
			}
		}
	}
	if vues != len(seuilsFournis) {
		t.Errorf("%d seuils pour %d règles trouvées : nom inconnu dans seuilsFournis", len(seuilsFournis), vues)
	}

	fournies := map[string]Regle{}
	for _, r := range ReglesMirador() {
		fournies[r.Nom] = r
	}
	// Le reste de l'expression ne bouge pas, et les deux bases suivent.
	r, _ := AvecSeuil(fournies["BaseCopieEnRetard"], 10)
	if strings.Count(r.Expr, "> 600") != 2 || strings.Contains(r.Expr, "300") {
		t.Errorf("BaseCopieEnRetard : %s", r.Expr)
	}
	// Réécrite par l'utilisateur, ou règle à lui : pas de case.
	for _, modifier := range []func(*Regle){
		func(r *Regle) { r.Expr += " and up == 1" },
		func(r *Regle) { r.Expr = strings.Replace(r.Expr, "> 300", "> 400", 1) },
		func(r *Regle) { r.Origine = "" },
	} {
		r := fournies["BaseCopieEnRetard"]
		modifier(&r)
		if _, ok := SeuilDeRegle(r); ok {
			t.Errorf("règle réécrite reconnue : %+v", r)
		}
		if _, err := AvecSeuil(r, 10); err == nil {
			t.Error("règle réécrite changée")
		}
	}
}

// Les textes ne citent plus le seuil, même dans une base d'avant.
func TestTextesSansSeuil(t *testing.T) {
	db, ctx, m := baseTest(t), t.Context(), time.Unix(1_800_000_000, 0)
	fournies := map[string]Regle{}
	var avant []Regle
	for _, r := range ReglesMirador() {
		fournies[r.Nom] = r
		if x, ok := textesAvecSeuil[r.Nom]; ok {
			if x.resume != "" {
				r.Resume = x.resume
			}
			if x.description != "" {
				r.Description = x.description
			}
			avant = append(avant, r)
		}
	}
	if len(avant) != len(textesAvecSeuil) {
		t.Fatalf("%d règles pour %d textes", len(avant), len(textesAvecSeuil))
	}
	for i := range avant {
		switch avant[i].Nom {
		case "SauvegardePBSAncienne": // seuil changé à la main : textes corrigés aussi
			avant[i], _ = AvecSeuil(avant[i], 50)
		case "MailBoitePleine": // texte de l'utilisateur : gardé
			avant[i].Description = "à moi"
		}
	}
	if _, err := Enregistrer(ctx, db, avant, "t", m); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, m); err != nil || n != len(avant)-1 {
		t.Errorf("%d règles corrigées (%v), %d attendues", n, err, len(avant)-1)
	}
	rs, err := ListerRegles(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		f := fournies[r.Nom]
		if r.Nom == "MailBoitePleine" {
			f.Description = "à moi"
		}
		if r.Resume != f.Resume || r.Description != f.Description {
			t.Errorf("%s : %q / %q", r.Nom, r.Resume, r.Description)
		}
		if s, ok := SeuilDeRegle(r); r.Nom == "SauvegardePBSAncienne" && (!ok || s.Valeur != 50) {
			t.Errorf("seuil perdu : %+v", s)
		}
	}
	if n, err := CorrigerRegles(ctx, db, m); err != nil || n != 0 {
		t.Errorf("second démarrage : %d règles encore changées (%v)", n, err)
	}
}
