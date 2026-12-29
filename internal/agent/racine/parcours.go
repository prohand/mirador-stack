// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"errors"
	"io"
	"io/fs"
	"os"

	"mirador-stack/internal/agent/memfiches"
)

// Parcours d'un dossier par morceaux (SPEC § 511 et 512). filepath.WalkDir lit
// tout un dossier d'un coup : un compte sans droits qui crée un million de
// fichiers dans /tmp ferait dépasser la mémoire permise à l'assistant root.

const (
	lotParcours   = 512     // entrées lues à la fois
	attenteMaxima = 8 << 20 // octets de noms de dossiers pas encore lus
)

// parcourir donne chaque entrée sous depart (sans depart lui-même), dans le
// désordre. voir rend fs.SkipDir pour ne pas entrer dans un dossier, une autre
// erreur pour tout arrêter. Un lien n'est jamais suivi.
func parcourir(depart string, voir func(chemin string, e fs.DirEntry) error) error {
	attente, octets, mem := []string{depart}, 0, memfiches.Ouvrir()
	for len(attente) > 0 {
		d := attente[len(attente)-1]
		attente = attente[:len(attente)-1]
		octets -= len(d)
		f, err := os.OpenFile(d, drapeauxSansLien, 0) // #nosec G304 -- dossier permis, lien final refusé
		if err != nil {
			if d == depart {
				return err
			}
			continue // disparu, illisible, ou remplacé par un lien
		}
		for {
			l, err := f.ReadDir(lotParcours)
			for _, e := range l {
				p := d + "/" + e.Name()
				mem.Fichier()
				if err := voir(p, e); err != nil {
					if errors.Is(err, fs.SkipDir) {
						continue
					}
					_ = f.Close()
					return err
				}
				if e.IsDir() {
					if octets += len(p); octets > attenteMaxima {
						_ = f.Close()
						return errTropGros
					}
					attente = append(attente, p)
				}
			}
			if err != nil || len(l) == 0 {
				if err != nil && !errors.Is(err, io.EOF) {
					_ = f.Close()
					return err // lu à moitié : ne pas dire « lu »
				}
				break
			}
		}
		_ = f.Close()
	}
	return nil
}
