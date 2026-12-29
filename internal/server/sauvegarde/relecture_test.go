// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func relue(t *testing.T, p *Planificateur) Relecture {
	t.Helper()
	r, _, err := LireRelecture(ctx, p.Sources.DB)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRelecture(t *testing.T) {
	src := preparer(t)
	maintenant := t0
	p := planificateurTest(t, src, &maintenant)
	tour := func() {
		t.Helper()
		if err := p.Tour(ctx); err != nil {
			t.Fatal(err)
		}
	}
	r := ReglagesDefaut()
	r.Actif = false
	if err := EcrireReglages(ctx, src.DB, r, "test", t0); err != nil {
		t.Fatal(err)
	}
	tour() // aucune archive : rien à relire, rien de noté
	if r := relue(t, p); r.Le != 0 {
		t.Fatalf("relecture sans archive : %+v", r)
	}
	e := lancer(t, p, 5)
	premiere := relue(t, p)
	if premiere.Archive != filepath.Base(e.Fichier) || premiere.Erreur != "" {
		t.Fatalf("première sauvegarde : %+v", premiere)
	}
	if l, _ := filepath.Glob(filepath.Join(src.Dossier, prefixeVerification+"*")); len(l) != 0 {
		t.Errorf("fichiers de travail restés : %v", l)
	}
	// Dans la semaine : pas relue.
	maintenant = maintenant.Add(24 * time.Hour)
	lancer(t, p, 5)
	if r := relue(t, p); r != premiere {
		t.Errorf("relue le lendemain : %+v", r)
	}
	// Une semaine après, planification arrêtée : relue quand même. Un octet
	// abîmé au milieu suffit.
	l, _ := Lister(DossierArchives(src.Dossier))
	brut, err := os.ReadFile(l[0].Chemin)
	if err != nil {
		t.Fatal(err)
	}
	brut[len(brut)/2] ^= 1
	if err := os.WriteFile(l[0].Chemin, brut, 0o600); err != nil {
		t.Fatal(err)
	}
	maintenant = maintenant.Add(7 * 24 * time.Hour)
	tour()
	abimee := relue(t, p)
	if abimee.Archive != l[0].Nom || abimee.Erreur == "" {
		t.Fatalf("archive abîmée pas vue : %+v", abimee)
	}
	maintenant = maintenant.Add(time.Hour)
	tour()
	if r := relue(t, p); r != abimee {
		t.Errorf("même archive relue pour rien : %+v", r)
	}
	// La suivante est relue aussitôt, sans attendre une semaine.
	e = lancer(t, p, 5)
	if r := relue(t, p); r.Archive != filepath.Base(e.Fichier) || r.Erreur != "" {
		t.Errorf("après réparation : %+v", r)
	}
}

// Disque plein pendant la relecture : l'archive n'y est pour rien.
func TestRelectureEmpechee(t *testing.T) {
	src := preparer(t)
	maintenant := t0
	p := planificateurTest(t, src, &maintenant)
	bonne := lancer(t, p, 5)
	avant := relue(t, p)
	maintenant = maintenant.Add(8 * 24 * time.Hour)
	placeSimulee(t, 1<<20, 100<<30, nil)
	if err := p.Tour(ctx); err == nil || !strings.Contains(err.Error(), "remise à plus tard") {
		t.Errorf("erreur attendue : %v", err)
	}
	if r := relue(t, p); r != avant {
		t.Errorf("archive %s accusée : %+v", bonne.Fichier, r)
	}
	if err := p.Tour(ctx); err != nil { // nouvel essai dans une heure seulement
		t.Error(err)
	}
	placeSimulee(t, 50<<30, 100<<30, nil)
	maintenant = maintenant.Add(2 * time.Hour)
	if err := p.Tour(ctx); err != nil {
		t.Error(err)
	}
	if r := relue(t, p); r.Le != maintenant.Unix() || r.Erreur != "" {
		t.Errorf("nouvel essai : %+v", r)
	}
}
