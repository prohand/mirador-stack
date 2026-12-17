// SPDX-License-Identifier: GPL-3.0-or-later

// Package atomique : écrire un fichier d'un seul coup (revue du 17/12).
//
// Le contenu est écrit dans un fichier temporaire du MÊME dossier, forcé
// sur le disque (fsync), puis renommé à la place de l'ancien ; le dossier
// est forcé à son tour pour que le renommage survive à une coupure. Après
// un arrêt brutal on trouve donc l'ancien fichier entier ou le nouveau
// entier, jamais un fichier vide ou coupé. Un fichier temporaire resté
// après un arrêt (« .nom.tmp-… ») est ignoré par les lecteurs et retiré
// par Nettoyer.
//
// Coût : un fsync du fichier et un du dossier par écriture (fichiers de
// quelques Kio, écrits au plus toutes les quelques minutes).
package atomique

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// prefixe des fichiers temporaires (« .masques.json.tmp-123 »).
const suffixeTmp = ".tmp-"

// Ecrire remplace chemin par contenu, droits perm.
func Ecrire(chemin string, contenu []byte, perm os.FileMode) error {
	dossier, nom := filepath.Split(chemin)
	if dossier == "" {
		dossier = "."
	}
	f, err := os.CreateTemp(dossier, "."+nom+suffixeTmp+"*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	garder := false
	defer func() {
		if !garder {
			_ = os.Remove(tmp)
		}
	}()
	_, err = f.Write(contenu)
	if err = errors.Join(err, f.Chmod(perm), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, chemin); err != nil {
		return err
	}
	garder = true
	SyncDossier(dossier)
	return nil
}

// SyncDossier force sur le disque un renommage fait dans dossier. Sans
// effet sous Windows (un dossier ne s'y ouvre pas ainsi ; NTFS journalise
// le renommage).
func SyncDossier(dossier string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dossier); err == nil { // #nosec G304 -- dossier de l'appelant
		_ = d.Sync()
		_ = d.Close()
	}
}

// Nettoyer retire les fichiers temporaires laissés dans dossier par un
// arrêt au milieu d'Ecrire ; rend leur nombre.
func Nettoyer(dossier string) int {
	entrees, err := os.ReadDir(dossier)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entrees {
		if !e.IsDir() && strings.HasPrefix(e.Name(), ".") && strings.Contains(e.Name(), suffixeTmp) {
			if os.Remove(filepath.Join(dossier, e.Name())) == nil {
				n++
			}
		}
	}
	return n
}
