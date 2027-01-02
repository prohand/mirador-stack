// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	scriptblocage "mirador-stack/deploy/blocage"
	"mirador-stack/internal/agent/config"
)

// TestPoserScriptBlocage (SPEC § 616) : le script du binaire est posé dans le
// dossier de l'assistant, seulement s'il est déjà installé sur la machine et si
// les mises à jour sont permises.
func TestPoserScriptBlocage(t *testing.T) {
	ancienDossier, ancienInstalle := dossierAssistant, scriptInstalle
	t.Cleanup(func() { dossierAssistant, scriptInstalle = ancienDossier, ancienInstalle })
	d := t.TempDir()
	dossierAssistant = d + "/"
	scriptInstalle = filepath.Join(t.TempDir(), "mirador-blocage")
	cible, pose := filepath.Join(d, "mirador-agent"), filepath.Join(d, "mirador-blocage.sh")
	oui := config.Agent{MajAuto: true, MajRacine: true}
	essai := func(quoi string, cfg config.Agent, cible string, message, present bool) {
		t.Helper()
		msg, err := PoserScriptBlocage(cfg, cible)
		if err != nil || (msg != "") != message {
			t.Errorf("%s : %q %v", quoi, msg, err)
		}
		b, err := os.ReadFile(pose)
		if (err == nil) != present || present && string(b) != string(scriptblocage.Script) {
			t.Errorf("%s : fichier posé %v, attendu %v", quoi, err == nil, present)
		}
	}
	essai("script pas installé", oui, cible, false, false)
	if err := os.WriteFile(scriptInstalle, []byte("#!/bin/sh\n"), 0o755); err != nil { // #nosec G306 -- script d'essai
		t.Fatal(err)
	}
	essai("lancé d'ailleurs", oui, filepath.Join(t.TempDir(), "mirador-agent"), false, false)
	essai("installé", oui, cible, true, true)
	if info, err := os.Stat(pose); err != nil || info.Mode().Perm()&0o022 != 0 {
		t.Errorf("le script posé ne doit être modifiable que par root : %v %v", info, err)
	}
	essai("déjà posé", oui, cible, false, true)
	_ = os.WriteFile(pose, []byte("vieux"), 0o600)
	essai("ancienne version posée", oui, cible, true, true)
	essai("MIRADOR_MAJ_RACINE=non", config.Agent{MajAuto: true}, cible, false, false)
	essai("remis", oui, cible, true, true)
	essai("MIRADOR_MAJ_AUTO=non", config.Agent{MajRacine: true}, cible, false, false)
	// Désinstallé par l'utilisateur : rien ne reste, rien n'est réinstallé.
	essai("remis", oui, cible, true, true)
	_ = os.Remove(scriptInstalle)
	essai("désinstallé", oui, cible, false, false)
	// Un lien à la place du script : pas lui.
	_ = os.Symlink("/bin/sh", scriptInstalle)
	essai("lien", oui, cible, false, false)

	// Le chemin où l'agent pose est celui où le script regarde.
	if !strings.Contains(string(scriptblocage.Script), "\nNOUVEAU="+ancienDossier+"mirador-blocage.sh\n") ||
		!strings.Contains(string(scriptblocage.Script), "\nBINAIRE="+ancienInstalle+"\n") {
		t.Error("chemins différents entre l'agent et le script")
	}
}
