// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math/big"
	"path/filepath"
	"slices"
	"strings"
)

// Clés SSH autorisées (SPEC § 398) : pour savoir quelle clé ouvre quelles
// machines, et repérer les clés trop faibles.
//
// Sortent d'ici : le compte, le genre de clé, sa taille et son empreinte
// SHA-256, celle que montre « ssh-keygen -lf ». Ni la clé, ni son commentaire
// (souvent « prénom@machine »), ni ses options.

// CleSSH : une clé autorisée pour un compte.
type CleSSH struct {
	Compte    string `json:"compte"`
	Genre     string `json:"genre"` // rsa, dsa, ecdsa, ed25519, autre
	Taille    int    `json:"taille,omitempty"`
	Empreinte string `json:"empreinte"` // « SHA256:… »
}

const maxClesSSH = 200 // par machine

// fichierCles : un fichier de clés et le compte qu'il ouvre.
type fichierCles struct{ chemin, compte string }

// TousLesComptes : un même fichier de clés pour tout le monde (chemin fixe
// dans AuthorizedKeysFile).
const TousLesComptes = "*"

const maxFichiersCles = 500

// fichiersCles : où sshd lit les clés de chaque compte (SPEC § 402). Motifs de
// sshd_config : %h dossier personnel, %u compte, %U son numéro, %% ; un chemin
// relatif part du dossier personnel. reseau : des dossiers personnels sur un
// montage réseau sont laissés de côté. trop : il y en a plus que les bornes.
func fichiersCles(racine string, motifs []string) (out []fichierCles, reseau, trop bool) {
	vus := map[string]bool{}
	ajouter := func(chemin, compte string) {
		if chemin = filepath.Clean(chemin); vus[chemin] || len(chemin) > 300 {
			return
		}
		if len(out) >= maxFichiersCles {
			trop = true
			return
		}
		vus[chemin] = true
		out = append(out, fichierCles{chemin, compte})
	}
	montes := montagesReseau(racine)
	passwd := strings.Split(string(lireSensible(racine, "/etc/passwd", false)), "\n")
	for _, m := range motifs {
		if filepath.IsAbs(m) && !strings.Contains(strings.ReplaceAll(m, "%%", ""), "%") {
			if m = strings.ReplaceAll(m, "%%", "%"); surReseau(m, montes) {
				reseau = true
			} else {
				ajouter(m, TousLesComptes)
			}
		}
	}
	dossiers := map[string]bool{} // comptés une fois : les comptes du système partagent les leurs
	for _, l := range passwd {
		c := strings.Split(l, ":")
		if len(c) < 7 || c[0] == "" || strings.Contains(c[0], "/") {
			continue
		}
		maison := filepath.Clean(c[5])
		avecMaison := filepath.IsAbs(maison) && maison != "/" && len(maison) <= 200
		if avecMaison {
			if !dossiers[maison] && len(dossiers) >= maxPersonnels {
				avecMaison, trop = false, true
			} else {
				dossiers[maison] = true
			}
		}
		for _, m := range motifs {
			if filepath.IsAbs(m) && !strings.Contains(strings.ReplaceAll(m, "%%", ""), "%") {
				continue // fait plus haut
			}
			if !filepath.IsAbs(m) && !strings.HasPrefix(m, "%h") {
				m = "%h/" + m
			}
			if strings.Contains(strings.ReplaceAll(m, "%%", ""), "%h") && !avecMaison {
				continue
			}
			f := strings.NewReplacer("%%", "%", "%h", maison, "%u", c[0], "%U", c[2]).Replace(m)
			switch {
			case !filepath.IsAbs(f):
			case surReseau(filepath.Clean(f), montes):
				reseau = true
			default:
				ajouter(f, c[0])
			}
		}
	}
	return out, reseau, trop
}

// clesAutorisees : clés de tous les comptes locaux, sans doublon. trop : la
// suite n'est pas montrée.
func clesAutorisees(racine string, fichiers []fichierCles) (out []CleSSH, trop bool) {
	for _, f := range fichiers {
		for _, l := range strings.Split(string(lireSensible(racine, f.chemin, true)), "\n") {
			k, ok := lireCleAutorisee(l)
			if !ok {
				continue
			}
			k.Compte = f.compte
			if slices.Contains(out, k) {
				continue
			}
			if len(out) >= maxClesSSH {
				return out, true
			}
			out = append(out, k)
		}
	}
	return out, false
}

// lireCleAutorisee : « [options] genre base64 [commentaire] ». Les options
// peuvent contenir des espaces entre guillemets.
func lireCleAutorisee(l string) (CleSSH, bool) {
	l = strings.TrimSpace(l)
	if l == "" || l[0] == '#' {
		return CleSSH{}, false
	}
	mots := motsCle(l)
	for i := 0; i+1 < len(mots) && i < 2; i++ {
		b, err := base64.StdEncoding.DecodeString(mots[i+1])
		if err != nil {
			continue
		}
		// Le genre est répété au début de la clé : c'est lui qui fait foi.
		genre, reste, ok := champCle(b)
		if !ok || string(genre) != mots[i] {
			continue
		}
		h := sha256.Sum256(b)
		k := CleSSH{Empreinte: "SHA256:" + base64.RawStdEncoding.EncodeToString(h[:])}
		k.Genre, k.Taille = genreCle(string(genre), reste)
		return k, true
	}
	return CleSSH{}, false
}

// motsCle : trois premiers mots, un espace entre guillemets ne coupe pas.
func motsCle(l string) (out []string) {
	debut, guillemets := -1, false
	for i := 0; i < len(l) && len(out) < 3; i++ {
		switch c := l[i]; {
		case (c == ' ' || c == '\t') && !guillemets:
			if debut >= 0 {
				out = append(out, l[debut:i])
			}
			debut = -1
			continue
		case c == '"' && (i == 0 || l[i-1] != '\\'):
			guillemets = !guillemets
		}
		if debut < 0 {
			debut = i
		}
	}
	if debut >= 0 && len(out) < 3 {
		out = append(out, l[debut:])
	}
	return out
}

// champCle : un champ de la clé (longueur sur 4 octets, puis contenu).
func champCle(b []byte) (champ, reste []byte, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if int64(n) > int64(len(b)-4) {
		return nil, nil, false
	}
	return b[4 : 4+n], b[4+n:], true
}

func genreCle(nom string, reste []byte) (string, int) {
	nom, certificat := strings.CutSuffix(nom, "-cert-v01@openssh.com")
	if certificat { // un nombre au hasard avant la clé
		_, reste, _ = champCle(reste)
	}
	taille := func(b []byte) int { return new(big.Int).SetBytes(b).BitLen() }
	switch {
	case nom == "ssh-rsa":
		_, suite, _ := champCle(reste) // exposant, puis module
		module, _, _ := champCle(suite)
		return "rsa", taille(module)
	case nom == "ssh-dss":
		p, _, _ := champCle(reste)
		return "dsa", taille(p)
	case nom == "ssh-ed25519", nom == "sk-ssh-ed25519@openssh.com":
		return "ed25519", 256
	case strings.HasPrefix(nom, "ecdsa-sha2-nistp"), strings.HasPrefix(nom, "sk-ecdsa-sha2-nistp"):
		_, t, _ := strings.Cut(strings.TrimSuffix(nom, "@openssh.com"), "nistp")
		return "ecdsa", map[string]int{"256": 256, "384": 384, "521": 521}[t]
	}
	return "autre", 0
}
