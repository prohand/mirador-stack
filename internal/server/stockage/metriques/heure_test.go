// SPDX-License-Identifier: GPL-3.0-or-later

package metriques

import (
	"os"
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// L'heure du serveur a été fausse : la progression des agrégats est dans le
// futur. On repart du dernier agrégat vrai (SPEC § 625).
func TestAgregatsApresHeureFausse(t *testing.T) {
	h := nouvelleHorloge(t0)
	dir := t.TempDir()
	m := ouvrir(t, dir, h)
	if err := m.Ecrire(ctx, []stockage.Serie{serie("x", "pc", pt(0, 2), pt(6*time.Minute, 4), pt(12*time.Minute, 6))}); err != nil {
		t.Fatal(err)
	}
	h.regler(t0.Add(24*time.Hour + 6*time.Minute))
	if err := m.Agreger(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.fichierProgression(), []byte(strconv.FormatInt(t0.Add(60*24*time.Hour).UnixMilli(), 10)), 0o600); err != nil {
		t.Fatal(err)
	}
	h.regler(t0.Add(24*time.Hour + 16*time.Minute))
	m = ouvrir(t, dir, h)
	defer m.Fermer()
	if err := m.Agreger(ctx); err != nil {
		t.Fatal(err)
	}
	if p := time.UnixMilli(m.lireProgression()); !p.Equal(t0.Add(15 * time.Minute)) {
		t.Errorf("progression %v", p.UTC())
	}
	q, err := m.agrege.Querier(t0.UnixMilli(), t0.Add(time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	ss, err := lireTout(ctx, q, toutLir, nom("x"))
	if err != nil || len(ss) != 1 || len(ss[0].Points) != 3 {
		t.Errorf("trois fenêtres attendues : %+v %v", ss, err)
	}
}

// Une mesure datée du futur fait refuser les vraies : c'est dit. Et tant que
// l'heure n'est pas sûre, la base n'efface rien pour son âge.
func TestMesuresDuFutur(t *testing.T) {
	h := nouvelleHorloge(t0)
	m := ouvrir(t, t.TempDir(), h)
	defer m.Fermer()
	if err := m.Ecrire(ctx, []stockage.Serie{serie("x", "pc", pt(0, 1), pt(20*time.Hour, 1))}); err != nil {
		t.Fatal(err)
	}
	if _, oui := m.Bloque(); oui {
		t.Error("20 h d'avance : les mesures passent encore")
	}
	if err := m.Ecrire(ctx, []stockage.Serie{serie("x", "pc", pt(72*time.Hour, 1))}); err != nil {
		t.Fatal(err)
	}
	if j, oui := m.Bloque(); !oui || !j.Equal(t0.Add(48*time.Hour)) {
		t.Errorf("refusées jusqu'au %v (%v)", j, oui)
	}
}

// Tant que l'heure n'est pas sûre, la base n'efface rien pour son âge ; dès
// qu'elle l'est, la conservation réglée s'applique.
func TestRienEffaceSansHeureSure(t *testing.T) {
	h := nouvelleHorloge(t0.Add(72 * time.Hour))
	m, err := Ouvrir(Options{Dossier: t.TempDir(), Maintenant: h.maintenant, rechargement: 100 * time.Millisecond,
		PurgePermise: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Fermer()
	if err := m.suivrePurge(false); err != nil {
		t.Fatal(err)
	}
	if err := m.Regler(Reglages{RetentionBrut: 24 * time.Hour, RetentionAgrege: 24 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	for d := time.Duration(0); d <= 72*time.Hour; d += time.Hour {
		if err := m.Ecrire(ctx, []stockage.Serie{serie("x", "pc", pt(d, 1))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.brut.Compact(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // trois relectures des blocs
	if p := plusAncien(m.brut); p != t0.UnixMilli() {
		t.Errorf("effacé pendant le doute : plus ancien %v", time.UnixMilli(p).UTC())
	}
	if err := m.suivrePurge(true); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if plusAncien(m.brut) > t0.Add(24*time.Hour).UnixMilli() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("conservation pas appliquée ensuite : plus ancien %v", time.UnixMilli(plusAncien(m.brut)).UTC())
}
