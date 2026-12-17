// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Revue du 16/12, SPEC § 230.3 : fonctions sans appel système, testées
// sous Linux comme ailleurs.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Position écrite d'un seul coup, sans fichier temporaire laissé.
func TestEcrireCurseur(t *testing.T) {
	dossier := t.TempDir()
	chemin := filepath.Join(dossier, "curseur")
	if err := ecrireCurseur(chemin, "a"); err != nil {
		t.Fatal(err)
	}
	if err := ecrireCurseur(chemin, "b"); err != nil {
		t.Fatal(err)
	}
	if brut, _ := os.ReadFile(chemin); string(brut) != "b\n" {
		t.Errorf("contenu %q", brut)
	}
	if e, _ := os.ReadDir(dossier); len(e) != 1 {
		t.Errorf("%d fichiers dans le dossier (temporaire laissé ?)", len(e))
	}
	if ecrireCurseur(filepath.Join(dossier, "absent", "curseur"), "c") == nil {
		t.Error("écriture dans un dossier absent : pas d'erreur")
	}
}

// Windows : un texte de plus de 32 Ki caractères est lu puis coupé, pas
// rendu vide ; au-delà de 1 Mi caractères, il n'est pas lu.
func TestTexteLongEvenement(t *testing.T) {
	if n, ok := tailleTexte(40 << 10); !ok || n != 40<<10 {
		t.Errorf("texte de 40 Ki caractères : %d %v (doit être lu)", n, ok)
	}
	if _, ok := tailleTexte(0); ok {
		t.Error("taille nulle acceptée")
	}
	if _, ok := tailleTexte(texteMaxEvenement + 1); ok {
		t.Error("texte démesuré accepté")
	}
	tampon := make([]uint16, 40<<10)
	if n := len(texteLu(tampon, 40<<10)); n != tailleMaxMessage {
		t.Errorf("texte converti : %d caractères (attendu %d)", n, tailleMaxMessage)
	}
	if n := len(texteLu(tampon, 10)); n != 10 {
		t.Errorf("texte court : %d caractères", n)
	}
}

// Windows : une erreur au milieu d'un tour rend quand même le numéro des
// événements déjà transmis (l'appelant le retient avant l'erreur).
func TestParcourirGardeLaPosition(t *testing.T) {
	panne := errors.New("EvtNext en échec")
	appels := 0
	dernier, lus, err := parcourir(10, 5000, func() (int, uint64, bool, error) {
		appels++
		if appels == 1 {
			return 3, 13, false, nil
		}
		return 0, 0, false, panne
	})
	if !errors.Is(err, panne) || dernier != 13 || lus != 3 {
		t.Errorf("après une erreur : dernier %d, lus %d, erreur %v (attendu 13, 3, panne)", dernier, lus, err)
	}
	// Fin normale ; maxi respecté.
	appels = 0
	dernier, lus, err = parcourir(10, 128, func() (int, uint64, bool, error) {
		appels++
		return 64, uint64(10 + 64*appels), false, nil
	})
	if err != nil || dernier != 138 || lus != 128 || appels != 2 {
		t.Errorf("maxi : dernier %d, lus %d, %d appels", dernier, lus, appels)
	}
	dernier, lus, _ = parcourir(10, 128, func() (int, uint64, bool, error) { return 0, 0, true, nil })
	if dernier != 10 || lus != 0 {
		t.Errorf("rien à lire : dernier %d, lus %d", dernier, lus)
	}
}
