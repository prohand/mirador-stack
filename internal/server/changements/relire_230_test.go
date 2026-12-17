// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

// Revue du 16/12 (SPEC § 230.2) : machine supprimée puis une nouvelle du
// même nom. Son état est effacé en base ; Relire vide aussi la mémoire du
// détecteur : la nouvelle machine n'hérite pas de l'ancien état (pas de
// faux « redémarrage », ni de paquets « nouveaux »).
func TestRelireApresSuppression(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)
	l := fauxLecteur{
		eNoyau: {ech(1, "instance", "pve1", "release", "6.8.12-4-pve"), ech(1, "instance", "pve2", "release", "6.8.12-4-pve")},
		eBoot:  {ech(float64(t0.Add(-48*time.Hour).Unix()), "instance", "pve1"), ech(float64(t0.Add(-48*time.Hour).Unix()), "instance", "pve2")},
	}
	det := &Detecteur{DB: db, Lecteur: l}
	if err := det.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	// Suppression de pve1 (comme flotte.oublierParNom), puis une nouvelle
	// machine pve1, autre noyau, démarrée il y a 10 min, paquets récents.
	if _, err := db.Exec(`DELETE FROM changements_etat WHERE cle LIKE '%|pve1' OR cle LIKE '%|pve1|%'`); err != nil {
		t.Fatal(err)
	}
	det.Relire()
	l[eNoyau] = []alertes.Echantillon{ech(1, "instance", "pve1", "release", "6.12.0-1-pve"), ech(1, "instance", "pve2", "release", "6.8.12-4-pve")}
	l[eBoot] = []alertes.Echantillon{ech(float64(t0.Add(-10*time.Minute).Unix()), "instance", "pve1"), ech(float64(t0.Add(-48*time.Hour).Unix()), "instance", "pve2")}
	l[ePaquets] = []alertes.Echantillon{ech(float64(t0.Add(-20*time.Minute).Unix()), "instance", "pve1", "package", "jq", "from", "", "to", "1.7.1")}
	if err := det.Tour(ctx, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if cs, _ := Lister(ctx, db, "pve1", time.Time{}, 50); len(cs) != 0 {
		t.Fatalf("nouvelle machine : rien à signaler, eu %+v", cs)
	}
}
