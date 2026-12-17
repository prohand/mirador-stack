// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Revue du 17/12 : à l'arrêt, les lots que Sauver n'a pas pu écrire sur
// disque (disque plein, carte SD en lecture seule…) sont comptés perdus
// dans le bilan (avant : retirés de la mémoire sans être comptés).
func TestBilanSauverEchec(t *testing.T) {
	cfg := cfgTest("http://127.0.0.1:1/") // serveur injoignable
	cfg.RacineSys = t.TempDir()
	cfg.TamponDisque = 1 << 20
	cfg.DossierTampon = filepath.Join(t.TempDir(), "tampon")
	a := Nouveau(cfg, "jeton-de-test-0123456789", journalMuet())
	a.ActiverTamponDisque()
	a.Cycle(time.Now(), true) // deux lots en mémoire (pas d'envoi)
	a.Cycle(time.Now(), false)
	if err := os.RemoveAll(cfg.DossierTampon); err != nil { // écriture impossible
		t.Fatal(err)
	}
	a.Sauver()
	if b := a.Bilan(); b.Perdus != 2 || b.DisqueMetriques != 0 {
		t.Fatalf("bilan : %+v (2 lots perdus attendus)", b)
	}
}
