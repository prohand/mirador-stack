// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
)

// ProcesseurPrisParHebergeur (SPEC § 540), avec les chiffres relevés le
// 29/12 sur un VPS : 1 % de steal toute la journée, 37 % pendant dix
// minutes, puis retour à 1 %, les programmes restant à 4 %. À côté, une
// machine vraiment occupée par ses programmes, sans steal : rien.
func TestProcesseurPrisParHebergeur(t *testing.T) {
	ctx := context.Background()
	donnees, db := tsdbTest(t), baseTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	debut, fin := t0.Add(10*time.Minute), t0.Add(20*time.Minute)
	steal := func(ts time.Time) float64 { // secondes cumulées
		s := 0.01 * ts.Sub(t0).Seconds()
		if ts.After(debut) {
			s += 0.36 * min(ts.Sub(debut), fin.Sub(debut)).Seconds()
		}
		return s
	}
	part := func(p float64) func(time.Time) float64 {
		return func(ts time.Time) float64 { return p * ts.Sub(t0).Seconds() }
	}
	for inst, modes := range map[string]map[string]func(time.Time) float64{
		"vps":    {"steal": steal, "user": part(.03), "system": part(.01), "iowait": part(.02), "idle": part(.5)},
		"occupe": {"steal": part(.02), "user": part(.95), "system": part(.02), "idle": part(.01)},
		"ancien": {"user": part(.95), "idle": part(.05)}, // Windows, FreeBSD : pas de steal
	} {
		for mode, v := range modes {
			for _, cpu := range []string{"0", "1"} {
				ecrirePoints(t, donnees, labels.FromStrings("__name__", "node_cpu_seconds_total", "instance", inst, "cpu", cpu, "mode", mode),
					t0, t0.Add(40*time.Minute), 30*time.Second, v)
			}
		}
	}
	var regle Regle
	for _, r := range ReglesMirador() {
		if r.Nom == "ProcesseurPrisParHebergeur" {
			regle = r
		}
	}
	if _, err := regle.Valider(); err != nil {
		t.Fatal(err)
	}
	if _, err := Enregistrer(ctx, db, []Regle{regle}, "test", t0); err != nil {
		t.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour) // pas de délai de démarrage dans ce test
	var sonne, finie time.Time
	for ts := t0.Add(5 * time.Minute); !ts.After(t0.Add(40 * time.Minute)); ts = ts.Add(time.Minute) {
		m.EvaluerTout(ctx, ts)
		n := 0
		for _, a := range m.EnCours() {
			if a.Etat != Active {
				continue
			}
			n++
			if a.Etiquettes.Get("instance") != "vps" {
				t.Errorf("%v : alerte sur %s", ts.Sub(t0), a.Etiquettes.Get("instance"))
			}
		}
		if n == 1 && sonne.IsZero() {
			sonne = ts
		}
		if n == 0 && !sonne.IsZero() && finie.IsZero() {
			finie = ts
		}
	}
	// Elle sonne pendant l'incident, pas après, et se referme seule.
	if d := sonne.Sub(debut); sonne.IsZero() || d < 5*time.Minute || d > 8*time.Minute {
		t.Errorf("sonne %v après le début", d)
	}
	if d := finie.Sub(fin); finie.IsZero() || d < 0 || d > 6*time.Minute {
		t.Errorf("finie %v après la fin", d)
	}

	l := NouveauLecteur(donnees, nil)
	raison := func(regle, inst string, ts time.Time) string {
		return l.RaisonAlerte(ctx, &Alerte{Regle: regle, Etiquettes: labels.FromStrings("instance", inst)}, ts)
	}
	const attendue = "37 % du processeur pris par l'hébergeur, 4 % utilisés par la machine"
	for _, nom := range []string{"CpuEleve", "LinuxCpuEleve", "LinuxChargeElevee", "LoadAverageEleve", "ProcesseurPrisParHebergeur"} {
		if r := raison(nom, "vps", fin); r != attendue {
			t.Errorf("%s : %q", nom, r)
		}
	}
	for _, x := range [][2]string{{"CpuEleve", "occupe"}, {"CpuEleve", "ancien"}, {"CpuEleve", "inconnue"}, {"CpuEleve", ""}, {"DisqueLent", "vps"}} {
		if r := raison(x[0], x[1], fin); r != "" {
			t.Errorf("%v : raison %q", x, r)
		}
	}
	if r := raison("CpuEleve", "vps", debut); r != "" { // 1 % : rien à dire
		t.Errorf("avant l'incident : %q", r)
	}

	// Anglais : résumé, description et raison sont traduits.
	c, err := compilerModele(regle.Resume)
	if err != nil {
		t.Fatal(err)
	}
	resume := remplir(c, "", map[string]string{"instance": "vps"}, 37.35)
	if resume != "37 % du processeur de vps pris par l'hébergeur" {
		t.Errorf("résumé : %q", resume)
	}
	for fr, en := range map[string]string{
		resume:             "37 % of the processor of vps taken by the hosting provider",
		attendue:           "37 % of the processor taken by the hosting provider, 4 % used by the machine",
		Libelle(regle.Nom): "Processor taken by the hosting provider",
	} {
		if v := i18n.Message(i18n.EN, fr); v != en {
			t.Errorf("anglais de %q : %q", fr, v)
		}
	}
	if i18n.Message(i18n.EN, regle.Description) == regle.Description {
		t.Error("description non traduite")
	}
}
