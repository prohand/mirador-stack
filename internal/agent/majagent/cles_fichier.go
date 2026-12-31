// SPDX-License-Identifier: GPL-3.0-or-later

package majagent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"mirador-stack/internal/signature"
)

// Clés publiques posées À L'INSTALLATION (choix du 11/11, SPEC § 18.25) :
// le script d'installation écrit les clés dans un fichier qui appartient à
// root (/etc/mirador-agent/cles-publiques.txt, 0644), que l'agent (utilisateur
// sans droits) peut lire mais pas modifier. Le serveur ne peut pas les
// changer à distance : même s'il est piraté, aucune mise à jour non signée
// par la clé privée de l'administrateur n'est acceptée.
//
// Les clés intégrées au binaire (cles/publiques.txt, facultatif : pour qui
// compile lui-même) s'ajoutent à celles du fichier.

// ClesMax : la clé actuelle et la suivante (rotation).
const ClesMax = 2

// ErrDroitsCles : le fichier de clés pourrait être modifié par l'agent.
var ErrDroitsCles = errors.New("fichier de clés modifiable par un autre utilisateur que root : refusé")

// ValiderCles : clés Ed25519 en base64, séparées par des virgules, des
// espaces ou des retours à la ligne (lignes « # » ignorées). Renvoie la
// liste nettoyée.
func ValiderCles(brut string) ([]string, error) {
	var out []string
	for _, l := range strings.Split(brut, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		for _, c := range strings.FieldsFunc(l, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			if _, _, err := cles(c); err != nil || signature.EstDouble(c) {
				return nil, fmt.Errorf("clé publique invalide (base64 de 32 octets attendu) : %q", c)
			}
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	if len(out) > ClesMax {
		return nil, fmt.Errorf("%d clés au plus (l'actuelle et la suivante)", ClesMax)
	}
	return out, nil
}

// ClesInstallees : clés intégrées + clés du fichier posé à l'installation,
// séparées par des virgules (format attendu par VerifierManifeste). Fichier
// absent : clés intégrées seules (vide = aucune mise à jour possible).
func ClesInstallees(chemin string) (string, error) {
	tout := []string{}
	if ClesPubliques != "" {
		tout = append(tout, strings.Split(ClesPubliques, ",")...)
	}
	if chemin != "" {
		brut, err := lireFichierCles(chemin, 4096)
		if err != nil {
			return "", err
		}
		ls, err := ValiderCles(string(brut))
		if err != nil {
			return "", fmt.Errorf("%s : %w", chemin, err)
		}
		chemin2 := FichierClesDoubles(chemin)
		brut, err = lireFichierCles(chemin2, 16<<10)
		if err != nil {
			return "", err
		}
		doubles, err := validerDoubles(string(brut))
		if err != nil {
			return "", fmt.Errorf("%s : %w", chemin2, err)
		}
		for _, c := range append(ls, doubles...) {
			if !slices.Contains(tout, c) {
				tout = append(tout, c)
			}
		}
	}
	return strings.Join(tout, ","), nil
}

// FichierClesDoubles : fichier des clés doubles, à côté de l'autre (SPEC §
// 578). À part : après un retour arrière, une version d'avant refuserait tout
// le fichier et ne se mettrait plus jamais à jour.
func FichierClesDoubles(chemin string) string {
	return strings.TrimSuffix(chemin, ".txt") + "-v2.txt"
}

// validerDoubles : une clé par ligne (lignes « # » ignorées).
func validerDoubles(brut string) (out []string, err error) {
	for _, l := range strings.Split(brut, "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if _, err := signature.LirePublique(l); err != nil {
			return nil, err
		}
		if out = append(out, l); len(out) > ClesMax {
			return nil, fmt.Errorf("%d clés au plus (l'actuelle et la suivante)", ClesMax)
		}
	}
	return out, nil
}

// lireFichierCles : fichier ordinaire que seul root peut modifier ; absent :
// rien. Trop gros : refusé (coupé, une clé manquerait sans le dire).
func lireFichierCles(chemin string, max int64) ([]byte, error) {
	st, err := os.Lstat(chemin)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s : fichier ordinaire attendu (pas un lien)", chemin)
	}
	if err := droitsSurs(st); err != nil {
		return nil, fmt.Errorf("%s : %w", chemin, err)
	}
	if st.Size() > max {
		return nil, fmt.Errorf("%s : fichier trop gros", chemin)
	}
	f, err := os.Open(chemin) // #nosec G304 -- chemin de la configuration locale (root)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, max))
}

// EmpreinteCle : 16 premiers caractères hexadécimaux du SHA-256 de la clé
// (octets bruts), pour comparer d'un coup d'œil la clé de l'interface, celle
// de mirador-release et celle écrite sur la machine (le script affiche la
// même : « base64 -d | sha256sum | cut -c1-16 »).
func EmpreinteCle(b64 string) string {
	k, err := signature.Octets(b64)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(k)
	return hex.EncodeToString(h[:])[:16]
}
