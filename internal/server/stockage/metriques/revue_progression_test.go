// SPDX-License-Identifier: GPL-3.0-or-later

package metriques

import (
	"os"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// Revue du 29/11 (S8) : fichier « progression » vide après un arrêt brutal
// (écrit sans fsync) : relu comme 0, l'agrégation repartait de 7 jours.
func TestRevueProgressionVide(t *testing.T) {
	dir := t.TempDir()
	h := nouvelleHorloge(t0)
	m := ouvrir(t, dir, h)
	var points []stockage.Point
	for i := 0; i < 30; i++ {
		points = append(points, pt(time.Duration(i)*30*time.Second, float64(i)))
	}
	if err := m.Ecrire(ctx, []stockage.Serie{serie("node_load1", "pc", points...)}); err != nil {
		t.Fatal(err)
	}
	if m.Sante.DerniereReussite().IsZero() {
		t.Error("écriture réussie non notée")
	}
	h.regler(t0.Add(24*time.Hour + 16*time.Minute))
	if err := m.Agreger(ctx); err != nil {
		t.Fatal(err)
	}
	attendu := m.lireProgression()
	if attendu != t0.Add(15*time.Minute).UnixMilli() {
		t.Fatalf("progression %d", attendu)
	}
	// Fichier vidé en cours de route : la valeur connue est gardée.
	if err := os.WriteFile(m.fichierProgression(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if p := m.lireProgression(); p != attendu {
		t.Fatalf("fichier vide : progression %d, %d attendue", p, attendu)
	}
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	// Redémarrage avec un fichier vide : reprise d'après la base agrégée,
	// pas depuis le début.
	if err := os.WriteFile(m.fichierProgression(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m = ouvrir(t, dir, h)
	defer m.Fermer()
	if p := m.lireProgression(); p != attendu {
		t.Fatalf("redémarrage, fichier vide : progression %d, %d attendue", p, attendu)
	}
	// Écriture : le fichier est complet (fsync avant renommage).
	if err := m.ecrireProgression(attendu + Fenetre.Milliseconds()); err != nil {
		t.Fatal(err)
	}
	if v, err := lireFichierProgression(m.fichierProgression()); err != nil || v != attendu+Fenetre.Milliseconds() {
		t.Fatalf("fichier relu : %d %v", v, err)
	}
	if _, err := os.Stat(m.fichierProgression() + ".tmp"); !os.IsNotExist(err) {
		t.Error("fichier temporaire resté")
	}
}
