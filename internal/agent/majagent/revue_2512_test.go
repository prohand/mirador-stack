// SPDX-License-Identifier: GPL-3.0-or-later

package majagent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// parcTest : un dossier de binaires avec « current » vers v.
func parcTest(t *testing.T, v string) (*Installateur, func(version string), func(nom string) bool) {
	t.Helper()
	dir := t.TempDir()
	_, priv := cleTest(t)
	inst := NewInstallateur(dir, "/inutile")
	inst.SelfTest = func(context.Context, string) error { return nil }
	if err := os.WriteFile(filepath.Join(dir, "mirador-agent-"+v), []byte("binaire "+v), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("mirador-agent-"+v, filepath.Join(dir, "current")); err != nil {
		t.Fatal(err)
	}
	installer := func(version string) {
		t.Helper()
		bin := []byte("binaire " + version)
		if err := inst.Installer(context.Background(), manifeste(priv, version, bin, false), bin); err != nil {
			t.Fatal(err)
		}
	}
	present := func(nom string) bool { // suit les liens
		_, err := os.Stat(filepath.Join(dir, nom))
		return err == nil
	}
	return inst, installer, present
}

// installerParScript : ce que fait le script d'installation relancé (binaire
// écrit, « current » changé), sans toucher à essai.json (ancien script).
func installerParScript(t *testing.T, inst *Installateur, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(inst.Dossier, "mirador-agent-"+version), []byte("script "+version), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := inst.basculer("mirador-agent-" + version); err != nil {
		t.Fatal(err)
	}
}

// N° 8 : script relancé pendant l'essai d'une mise à jour : la version qu'il
// a mise en service n'est ni supprimée ni remplacée.
func TestRevue2512ScriptPendantEssai(t *testing.T) {
	inst, installer, present := parcTest(t, "1.2.2")
	installer("1.2.3")
	installerParScript(t, inst, "1.2.4")
	if e, err := inst.EnEssai(); e != nil || err != nil {
		t.Errorf("essai d'une autre version encore vu : %+v, %v", e, err)
	}
	if err := inst.Confirmer(); err != nil {
		t.Fatal(err)
	}
	if !present("current") {
		t.Fatal("la version en service a été supprimée")
	}
	if err := inst.RetourArriere("x"); err == nil {
		t.Error("retour arrière fait pour un essai qui ne concerne pas la version en service")
	}
	if present("essai.json") {
		t.Error("vieil essai gardé : il annulerait plus tard une version réinstallée")
	}
}

// La version en service est gardée même si l'essai change pendant le nettoyage.
func TestRevue2512NettoyerGardeLesLiens(t *testing.T) {
	inst, installer, present := parcTest(t, "1.2.2")
	installer("1.2.3")
	inst.nettoyer("mirador-agent-9.9.9")
	if !present("current") || !present("precedent") {
		t.Fatal("version en service ou précédente supprimée")
	}
}

// Retour arrière vers un binaire absent : refusé, l'agent démarre encore.
func TestRevue2512RetourSansBinaire(t *testing.T) {
	inst, installer, present := parcTest(t, "1.2.2")
	installer("1.2.3")
	_ = os.Remove(filepath.Join(inst.Dossier, "mirador-agent-1.2.2"))
	if err := inst.RetourArriere("x"); err == nil {
		t.Error("retour vers un binaire absent accepté")
	}
	if !present("current") {
		t.Error("« current » vise un binaire absent")
	}
}

// N° 23 : l'échec d'une version est oublié quand une autre réussit, mais pas
// avant (sinon la version cassée serait réinstallée en boucle).
func TestRevue2512EchecOublie(t *testing.T) {
	inst, installer, present := parcTest(t, "1.2.2")
	installer("1.2.3")
	if err := inst.RetourArriere("injoignable"); err != nil {
		t.Fatal(err)
	}
	if v, _ := inst.DernierEchec(); v != "1.2.3" {
		t.Fatalf("échec perdu : %q", v)
	}
	installer("1.2.4")
	if err := inst.Confirmer(); err != nil {
		t.Fatal(err)
	}
	if v, r := inst.DernierEchec(); v != "" || present("echec.json") {
		t.Errorf("échec encore affiché : %s %s", v, r)
	}

	// Version suivante posée par le script, sans mise à jour automatique.
	inst, installer, _ = parcTest(t, "1.2.2")
	installer("1.2.3")
	if err := inst.RetourArriere("injoignable"); err != nil {
		t.Fatal(err)
	}
	installerParScript(t, inst, "1.2.4")
	if v, _ := inst.DernierEchec(); v != "" {
		t.Errorf("échec de %s encore affiché après une installation par le script", v)
	}
}
