// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	essais "mirador-stack/internal/sondes"
)

func contenus(eff []essais.Sonde) (out string) {
	for _, s := range eff {
		out += s.Nom + "=" + s.Contenu + s.Question + " "
	}
	return out
}

// Revue du 25/12, n° 31 : une sonde en pause n'est plus envoyée au
// collecteur (SPEC § 244). À la reprise, les trois repartent ensemble.
// Avant : une par heure.
func TestContenuRepriseApresPause(t *testing.T) {
	g := GardeContenu{Fichier: filepath.Join(t.TempDir(), "sondes-contenu.json")}
	h := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	s := func(nom, texte string) essais.Sonde {
		return essais.Sonde{Nom: nom, Type: essais.HTTP, Cible: "http://192.168.1.2/" + nom, Contenu: texte}
	}
	tous := []essais.Sonde{s("a", "x"), s("b", "y"), s("c", "z")}
	g.appliquer(tous, h)
	g.appliquer(nil, h.Add(48*time.Hour))
	if eff, revoir := g.appliquer(tous, h.Add(49*time.Hour)); contenus(eff) != "a=x b=y c=z " || !revoir.IsZero() {
		t.Fatalf("reprise : %s(revoir %v)", contenus(eff), revoir)
	}
	// Garde intacte : textes changés pendant la pause, une seule question
	// nouvelle ; pas plus en alternant pauses et reprises.
	g.appliquer(nil, h.Add(50*time.Hour))
	if eff, revoir := g.appliquer([]essais.Sonde{s("a", "x2"), s("b", "y2"), s("d", "w")}, h.Add(51*time.Hour)); contenus(eff) != "a=x2 b=y " || revoir.IsZero() {
		t.Fatalf("textes changés à la reprise : %s(revoir %v)", contenus(eff), revoir)
	}
	g.appliquer(nil, h.Add(51*time.Hour+5*time.Minute))
	if eff, _ := g.appliquer([]essais.Sonde{s("a", "x3"), s("b", "y3")}, h.Add(51*time.Hour+10*time.Minute)); contenus(eff) != "a=x2 b=y " {
		t.Fatalf("texte nouveau accepté avant l'heure : %s", contenus(eff))
	}
}

// Un motif DNS gardé sans son nom demandé (état d'avant le 17/12) n'est pas
// mémorisé : il aurait permis de demander n'importe quel nom à la reprise.
func TestContenuDNSSansQuestionOublie(t *testing.T) {
	fichier := filepath.Join(t.TempDir(), "sondes-contenu.json")
	if err := os.WriteFile(fichier, []byte(`{"le":1765965600,"valeurs":{"dns|dns|192.168.1.1":{"contenu":"192.168.1.9"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	g := GardeContenu{Fichier: fichier}
	h := time.Unix(1765965600, 0)
	g.appliquer(nil, h.Add(time.Minute))
	dns := essais.Sonde{Nom: "dns", Type: essais.DNS, Cible: "192.168.1.1", Question: "secret.lan", Contenu: "192.168.1.9"}
	if eff, revoir := g.appliquer([]essais.Sonde{dns}, h.Add(2*time.Minute)); len(eff) != 0 || revoir.IsZero() {
		t.Fatalf("question nouvelle acceptée : %s", contenus(eff))
	}
}
