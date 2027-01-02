// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"

	scriptblocage "mirador-stack/deploy/blocage"
	"mirador-stack/internal/agent/config"
)

// Mise à jour du script mirador-blocage (SPEC § 616).
//
// Ce script, installé à la main par l'utilisateur, tourne en root : il ne doit
// jamais prendre une nouvelle version venue du serveur. L'assistant root pose
// donc celle qui est DANS son propre binaire, dont root a vérifié la signature,
// et seulement dans son dossier (il ne peut pas écrire ailleurs). C'est le
// script qui vient la prendre, l'essaie, puis se remplace.

// scriptInstalle : script déjà installé sur cette machine ; absent, l'assistant
// ne pose rien (il n'installe jamais le blocage lui-même).
var scriptInstalle = "/usr/local/sbin/mirador-blocage"

// PoserScriptBlocage : renvoie un message si une nouvelle version vient d'être
// posée, "" s'il n'y avait rien à faire. Mêmes interdictions que la mise à jour
// de l'assistant (MIRADOR_MAJ_AUTO, MIRADOR_MAJ_RACINE) : le fichier déjà posé
// est alors retiré.
func PoserScriptBlocage(cfg config.Agent, cible string) (string, error) {
	if filepath.Clean(cible) != dossierAssistant+"mirador-agent" {
		return "", nil // lancé d'ailleurs (essai à la main)
	}
	dest := dossierAssistant + "mirador-blocage.sh"
	info, err := os.Lstat(scriptInstalle)
	if !cfg.MajAuto || !cfg.MajRacine || err != nil || !info.Mode().IsRegular() {
		if err := os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "", nil
	}
	if deja, err := lireSansLien(dest, 1<<20); err == nil && bytes.Equal(deja, scriptblocage.Script) {
		return "", nil
	}
	tmp := dest + ".nouveau"
	if err := ecrireEntier(tmp, scriptblocage.Script, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", errors.Join(err, os.Remove(tmp))
	}
	return "script mirador-blocage posé : pris à sa prochaine lecture s'il est plus récent", nil
}
