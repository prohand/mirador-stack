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

// clesAutorisees : clés de tous les comptes locaux, sans doublon.
func clesAutorisees(racine string) (out []CleSSH) {
	comptes := comptesParDossier(racine)
	for _, p := range personnels(racine) {
		for _, f := range []string{"authorized_keys", "authorized_keys2"} {
			for _, l := range strings.Split(string(lireSensible(racine, p+"/.ssh/"+f, true)), "\n") {
				k, ok := lireCleAutorisee(l)
				if !ok {
					continue
				}
				k.Compte = comptes[p]
				if len(out) >= maxClesSSH {
					return out
				}
				if !slices.Contains(out, k) {
					out = append(out, k)
				}
			}
		}
	}
	return out
}

// comptesParDossier : premier compte de chaque dossier personnel.
func comptesParDossier(racine string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(string(lireSensible(racine, "/etc/passwd", false)), "\n") {
		if c := strings.Split(l, ":"); len(c) >= 7 {
			if d := filepath.Clean(c[5]); out[d] == "" {
				out[d] = c[0]
			}
		}
	}
	return out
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
	nom = strings.TrimSuffix(nom, "-cert-v01@openssh.com")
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
