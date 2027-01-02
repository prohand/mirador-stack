// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/fluxbloques"
)

// Revue du 02/01 : chaque essai échouait avant sa correction.

func (b *banc) echecsSSHEssai(t *testing.T) {
	t.Helper()
	ssh, err := fluxbloques.NouveauxEchecsSSH(t.Context(), b.db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if b.c.opt.Flux == nil {
		b.c.opt.Flux = &fluxbloques.Flux{}
	}
	b.c.opt.Flux.SSH = ssh
}

// aParis : fuseau de l'interface pendant un essai.
func aParis(t *testing.T) {
	t.Helper()
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	avant := fuseau.Load()
	fuseau.Store(paris)
	t.Cleanup(func() { fuseau.Store(avant) })
}

// N° 52 : un réseau suivi gardait ses chiffres, puis retombait à zéro le
// lendemain du blocage d'un autre.
func TestReseauxSuivisComptesEnsemble(t *testing.T) {
	b := nouveauBanc(t)
	b.geoEssai(t)
	b.blocagesEssai(t)
	b.echecsSSHEssai(t)
	j := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= 3; i++ {
		b.executer(t, `INSERT INTO ssh_echecs(jour, ip, machine, n) VALUES (?, ?, 'web1', 3)`, j.Unix()-int64(i)*86400, fmt.Sprintf("91.1.0.%d", i))
	}
	tour := func(x time.Time) []reseauSuivi {
		t.Helper()
		if err := b.c.tourReseauxSuivis(t.Context(), x); err != nil {
			t.Fatal(err)
		}
		r, _ := b.c.lireReseauxSuivis(t.Context())
		return r
	}
	l := []reseauSuivi{{Nom: "Exemple <Cloud>", Le: j.AddDate(0, 0, -5).Unix(), IPs: []string{"91.1.0.200"}}}
	if err := b.c.ecrireReseauxSuivis(t.Context(), l, "t", j); err != nil {
		t.Fatal(err)
	}
	r := tour(j.Add(-20 * time.Minute))
	if r[0].Passees != 3 {
		t.Fatalf("premier compte : %+v", r[0])
	}
	// Bloqué la veille au soir.
	r = append(r, reseauSuivi{Nom: "Autre", Le: j.Add(-4 * time.Hour).Unix(), IPs: []string{"111.0.0.1"}})
	if err := b.c.ecrireReseauxSuivis(t.Context(), r, "t", j); err != nil {
		t.Fatal(err)
	}
	if r = tour(j.Add(10 * time.Minute)); r[0].Passees != 3 || r[1].Vu == 0 {
		t.Errorf("après minuit : %+v", r)
	}
	// Un réseau bloqué aujourd'hui ne fait pas tout recompter à chaque passage.
	r = append(r, reseauSuivi{Nom: "Encore un", Le: j.Add(11 * time.Minute).Unix()})
	if err := b.c.ecrireReseauxSuivis(t.Context(), r, "t", j); err != nil {
		t.Fatal(err)
	}
	if vu := r[0].Vu; tour(j.Add(12 * time.Minute))[0].Vu != vu {
		t.Error("recompté deux minutes après")
	}
}

// N° 53 : à Paris, le mois était figé avant la fin de son dernier jour UTC.
func TestRapportFigeMoisFini(t *testing.T) {
	b := nouveauBanc(t)
	b.echecsSSHEssai(t)
	aParis(t)
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 't')`, clePointsDepuis, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).Unix())
	dernier := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	b.executer(t, `INSERT INTO ssh_echecs(jour, ip, machine, n) VALUES (?, '91.1.0.1', 'web1', 100)`, dernier.Unix())
	figer := func(x time.Time) rapportMois {
		t.Helper()
		if err := b.c.figerRapport(t.Context(), x); err != nil {
			t.Fatal(err)
		}
		r, _, _ := b.c.lireRapport(t.Context(), "2026-11")
		return r
	}
	if figer(dernier.Add(23*time.Hour + 5*time.Minute)).Fini { // 0 h 05 le 1er, à Paris
		t.Error("figé avant la fin du jour UTC")
	}
	b.executer(t, `UPDATE ssh_echecs SET n = 900`)
	if r := figer(dernier.Add(24*time.Hour + time.Minute)); !r.Fini || r.Jours["2026-11-30"].SSH != 900 {
		t.Errorf("30/11 : %+v", r)
	}
}

// N° 54 : « mêmes jours » du mois d'avant, autour de minuit.
func TestMoisAvantMemesJours(t *testing.T) {
	b := nouveauBanc(t)
	aParis(t)
	b.executer(t, `INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES ('2026-12', 1, '{"mois":"2026-12","fini":true,"jours":{"2026-12-01":{"ssh":1},"2026-12-20":{"ssh":1000}}}')`)
	ssh := func(mois string, x time.Time) int {
		return b.c.moisAvant(t.Context(), i18n.FR, mois, true, x).SSH
	}
	if n := ssh("2027-01", time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)); n != 0 { // 0 h 30 à Paris
		t.Errorf("aucun jour UTC encore : %d", n)
	}
	if n := ssh("2027-01", time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)); n != 1 {
		t.Errorf("le 1er : %d, 1 attendu", n)
	}
	// À l'ouest, le jour UTC est déjà dans le mois suivant : tout le mois.
	if n := ssh("2027-01", time.Date(2027, 2, 1, 1, 0, 0, 0, time.UTC)); n != 1001 {
		t.Errorf("dernier soir à l'ouest : %d, 1001 attendu", n)
	}
}

// N° 56 : connexions ratées, page quittée ou base occupée.
func TestEchecsConsoleGardes(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	compte := func() int {
		_, n, err := b.c.refusConsole(context.Background(), m, m, "")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for range 5 {
		b.c.noterEchec("203.0.113.9", "x", "essai")
	}
	annule, fin := context.WithCancel(context.Background())
	fin()
	_, _, _ = b.c.refusConsole(annule, m, m, "")
	if n := compte(); n != 5 {
		t.Errorf("page quittée : %d, 5 attendues", n)
	}
	b.c.noterEchec("203.0.113.9", "x", "essai")
	b.executer(t, `ALTER TABLE console_echecs RENAME TO console_echecs_x`)
	b.c.ecrireEchecs(context.Background(), m)
	b.c.noterEchec("203.0.113.9", "x", "essai")
	b.executer(t, `ALTER TABLE console_echecs_x RENAME TO console_echecs`)
	if n := compte(); n != 7 {
		t.Errorf("écriture ratée : %d, 7 attendues", n)
	}
}
