// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mirador-stack/internal/agent/config"
)

// Dossiers et fichiers choisis par l'utilisateur (SPEC § 511) : une empreinte
// par fichier, pour savoir qu'il a été ajouté, changé ou effacé. Le contenu ne
// sort jamais de la machine.
//
// L'empreinte est mélangée avec l'identité de la machine, que le serveur ne
// connaît pas : il ne peut pas deviner un contenu court (un mot de passe
// seul dans un fichier) en essayant toutes les valeurs.

// DossierChoisi : un chemin demandé, et ce qui a été lu.
type DossierChoisi struct {
	Chemin   string            `json:"chemin"`
	Fichiers []FichierSensible `json:"fichiers,omitempty"`
	// Ecarte : pourquoi il n'est pas suivi (absent, trop, reseau, refuse) ;
	// vide : suivi.
	Ecarte string `json:"ecarte,omitempty"`
}

const (
	maxFichiersChoisis  = 200 // par dossier
	maxFichiersChoisisM = 400 // par machine
	maxProfondeur       = 5
)

// lireChoisis : chemins déjà validés (config.ValiderCheminSurveille).
func lireChoisis(racine string, chemins []string) (out []DossierChoisi) {
	if len(chemins) == 0 {
		return nil
	}
	reseau := montagesReseau(racine)
	sel := lirePetit(racine+"/etc/machine-id", 64)
	total := 0
	for _, c := range chemins {
		d := DossierChoisi{Chemin: c}
		switch l, err := listerChoisis(racine, c, reseau); {
		case errors.Is(err, fs.ErrNotExist):
			d.Ecarte = "absent"
		case errors.Is(err, errReseau):
			d.Ecarte = "reseau"
		case errors.Is(err, errTropGros) || total+len(l) > maxFichiersChoisisM:
			d.Ecarte = "trop"
		case err != nil:
			d.Ecarte = "refuse"
		default:
			total += len(l)
			for _, f := range l {
				if e := empreinteChoisi(racine, f, sel); e != "" {
					d.Fichiers = append(d.Fichiers, FichierSensible{f, e})
				}
			}
		}
		out = append(out, d)
	}
	return out
}

var errReseau = errors.New("partage réseau")

// listerChoisis : fichiers ordinaires d'un chemin ; les liens ne sont pas
// suivis, sauf si le chemin demandé en est un (il doit alors mener dans un
// dossier permis).
func listerChoisis(racine, chemin string, reseau []string) (out []string, err error) {
	if surReseau(chemin, reseau) {
		return nil, errReseau
	}
	reel, err := filepath.EvalSymlinks(racine + chemin)
	if err != nil {
		return nil, err
	}
	reel = strings.TrimPrefix(reel, racine)
	if config.ValiderCheminSurveille(reel) != nil {
		return nil, errors.New("lien hors des dossiers permis")
	}
	if surReseau(reel, reseau) {
		return nil, errReseau
	}
	n := 0
	err = filepath.WalkDir(racine+reel, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // effacé entre-temps, ou illisible
		}
		if n++; n > 20*maxFichiersChoisis {
			return errTropGros
		}
		vu := chemin + strings.TrimPrefix(strings.TrimPrefix(p, racine), reel)
		switch {
		case e.IsDir():
			if strings.Count(strings.TrimPrefix(vu, chemin), "/") >= maxProfondeur || surReseau(vu, reseau) {
				return fs.SkipDir
			}
		case e.Type().IsRegular() && !passager(e.Name()):
			if len(out) >= maxFichiersChoisis {
				return errTropGros
			}
			out = append(out, vu)
		}
		return nil
	})
	return out, err
}

// passager : fichiers d'un éditeur ouvert, sans intérêt.
func passager(nom string) bool {
	return strings.HasSuffix(nom, "~") || strings.HasSuffix(nom, ".swp") || strings.HasPrefix(nom, ".#") || strings.HasSuffix(nom, ".swx")
}

func empreinteChoisi(racine, chemin, sel string) string {
	f, err := ouvrirSur(racine+chemin, false, func(reel string) bool {
		return config.ValiderCheminSurveille(strings.TrimPrefix(reel, racine)) == nil
	})
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	_, _ = io.WriteString(h, "mirador-choisi\x00"+sel+"\x00")
	// Gros fichier : sa taille et sa date suffisent, sans le lire.
	if i, err := f.Stat(); err != nil {
		return ""
	} else if i.Size() > tailleMaxSensible {
		_, _ = fmt.Fprintf(h, "%d %d", i.Size(), i.ModTime().UnixNano())
	} else if _, err := io.Copy(h, io.LimitReader(f, tailleMaxSensible)); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// CheminsDistants lit SEULEMENT la clé « fichiers_surveilles » de la dernière
// configuration reçue du serveur, avec les mêmes précautions que
// MotifsDistants : fichier non fiable, chaque chemin revérifié par root.
func CheminsDistants(chemin string) (chemins []string, err error) {
	var doc struct {
		Fichiers []string `json:"fichiers_surveilles"`
	}
	if ok, err := lireConfigDistante(chemin, &doc); !ok {
		return nil, err
	}
	refuses := 0
	for i, c := range doc.Fichiers {
		if i >= config.MaxCheminsSurveilles || config.ValiderCheminSurveille(c) != nil {
			refuses++
			continue
		}
		chemins = append(chemins, c)
	}
	if refuses > 0 {
		err = fmt.Errorf("%d chemin(s) à surveiller venus du serveur refusés", refuses)
	}
	return chemins, err
}

// lireConfigDistante : la configuration gardée par l'agent, dans doc. Faux :
// absente ou illisible.
func lireConfigDistante(chemin string, doc any) (bool, error) {
	f, err := os.OpenFile(chemin, drapeauxSansLien, 0) // #nosec G304 -- chemin de la configuration locale
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil // pas encore de configuration distante
		}
		return false, errors.New("configuration distante gardée : ouverture refusée (lien symbolique ?)")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > tailleMaxConfigDistante {
		return false, errors.New("configuration distante gardée : pas un petit fichier ordinaire")
	}
	if json.NewDecoder(io.LimitReader(f, tailleMaxConfigDistante)).Decode(doc) != nil {
		return false, errors.New("configuration distante gardée illisible")
	}
	return true, nil
}

// cheminsSurveilles : ceux du fichier local, puis ceux de l'interface.
func cheminsSurveilles(cfg config.Agent) []string {
	out := slices.Clone(cfg.FichiersSurveilles)
	for _, c := range cfg.FichiersAjout {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}
