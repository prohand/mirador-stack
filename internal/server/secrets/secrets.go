// SPDX-License-Identifier: GPL-3.0-or-later

// Package secrets chiffre les secrets gardés dans la base SQLite (clé SSH de
// sauvegarde, secret S3, plus tard tokens des canaux de notification) avec la
// clé des secrets du serveur (fichier séparé, jamais dans la base ni dans les
// sauvegardes).
//
// Format : "chiffre:v1:" + base64(nonce | AES-256-GCM(secret)). L'usage du
// secret (ex. "sauvegarde.sftp.cle_ssh") est lié au chiffré : un secret copié
// dans un autre champ ne se déchiffre pas.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const prefixe = "chiffre:v1:"

// ErrSecret : clé fausse ou valeur modifiée.
var ErrSecret = errors.New("secret illisible : clé des secrets différente ou valeur modifiée")

func aead(cle []byte) (cipher.AEAD, error) {
	if len(cle) != 32 {
		return nil, errors.New("clé des secrets : 32 octets attendus")
	}
	k, err := hkdf.Key(sha256.New, cle, nil, "mirador-secrets-v1", 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// EstChiffre : la valeur est déjà au format chiffré.
func EstChiffre(v string) bool { return strings.HasPrefix(v, prefixe) }

// Chiffrer renvoie la valeur à garder en base.
func Chiffrer(cle []byte, usage, clair string) (string, error) {
	a, err := aead(cle)
	if err != nil {
		return "", err
	}
	n := make([]byte, a.NonceSize())
	if _, err := rand.Read(n); err != nil {
		return "", err
	}
	return prefixe + base64.StdEncoding.EncodeToString(a.Seal(n, n, []byte(clair), []byte(usage))), nil
}

// Dechiffrer relit une valeur gardée en base.
func Dechiffrer(cle []byte, usage, valeur string) (string, error) {
	if !EstChiffre(valeur) {
		return "", errors.New("secret non chiffré")
	}
	a, err := aead(cle)
	if err != nil {
		return "", err
	}
	brut, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(valeur, prefixe))
	if err != nil || len(brut) < a.NonceSize()+a.Overhead() {
		return "", ErrSecret
	}
	clair, err := a.Open(nil, brut[:a.NonceSize()], brut[a.NonceSize():], []byte(usage))
	if err != nil {
		return "", ErrSecret
	}
	return string(clair), nil
}

// Masque : texte mis à la place d'un secret dans ce qui est montré ou
// exporté « sans secret ». À l'import, il veut dire « garder la valeur
// actuelle ».
const Masque = "***"

// Masquer remplace par Masque tous les secrets chiffrés d'un document JSON
// déjà décodé (tables, listes, textes), à n'importe quelle profondeur. Le
// document est modifié sur place et renvoyé. Sert au journal d'audit et à
// l'export « sans secret » : un texte chiffré n'est pas lisible sans la clé,
// mais il n'a rien à faire là (audit du 16/11, SPEC § 34).
func Masquer(v any) any {
	switch x := v.(type) {
	case string:
		if EstChiffre(x) {
			return Masque
		}
	case map[string]any:
		for k, e := range x {
			x[k] = Masquer(e)
		}
	case []any:
		for i, e := range x {
			x[i] = Masquer(e)
		}
	}
	return v
}

// MasquerJSON : comme Masquer, pour un document JSON en texte. Un document
// vide ou illisible est rendu tel quel (rien à masquer).
func MasquerJSON(doc string) string {
	if !strings.Contains(doc, prefixe) {
		return doc
	}
	var v any
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		// Illisible mais avec un secret chiffré dedans : on ne garde rien.
		return `"(document illisible, non gardé)"`
	}
	b, err := json.Marshal(Masquer(v))
	if err != nil {
		return `"(document illisible, non gardé)"`
	}
	return string(b)
}

// champsSecrets : champs d'une configuration d'agent ou de collecteur qui
// portent un secret, chiffré ou non.
var champsSecrets = map[string]bool{"mot_de_passe": true, "cle_chiffrement": true, "communaute": true, "cle_api": true, "jeton": true, "cle_2fa": true}

// Champs applique f à chaque secret écrit en clair (champs connus, ni vide,
// ni « *** », ni déjà chiffré) d'un document JSON décodé, sur place.
func Champs(v any, f func(clair string) (string, error)) error {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if s, ok := e.(string); ok {
				if !champsSecrets[k] || s == "" || s == Masque || EstChiffre(s) {
					continue
				}
				n, err := f(s)
				if err != nil {
					return err
				}
				x[k] = n
			} else if err := Champs(e, f); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range x {
			if err := Champs(e, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// MasquerConfig : comme MasquerJSON, pour une configuration d'agent : un
// secret écrit en clair (fichier importé, commande) est masqué aussi
// (SPEC § 313).
func MasquerConfig(doc string) string {
	var v any
	if doc == "" || json.Unmarshal([]byte(doc), &v) != nil {
		return MasquerJSON(doc)
	}
	change := false
	_ = Champs(v, func(string) (string, error) { change = true; return Masque, nil })
	if !change {
		return MasquerJSON(doc)
	}
	b, err := json.Marshal(Masquer(v))
	if err != nil {
		return `"(document illisible, non gardé)"`
	}
	return string(b)
}

// Garder remet, dans un document JSON décodé, la valeur actuelle à la place
// de chaque Masque (import d'un export « sans secret »). Les listes de
// tables sont rapprochées par leur champ « machine » s'il existe (puis par
// « adresse » si plusieurs ont la même machine), sinon par leur rang.
// Erreur si un Masque n'a aucune valeur actuelle à reprendre.
//
// Un secret déjà chiffré (export « avec secrets chiffrés ») n'est repris que
// s'il est identique à la valeur actuelle au même endroit : sinon il
// pourrait partir vers un autre hôte (nouvel équipement, adresse changée,
// secret d'un autre équipement recopié). SPEC § 181 (revue du 10/12) :
// avant, seul « *** » était contrôlé.
func Garder(nouveau, actuel any) (any, error) {
	switch x := nouveau.(type) {
	case string:
		a, _ := actuel.(string)
		if x == Masque {
			if !EstChiffre(a) {
				return nil, errors.New("secret « *** » sans valeur actuelle à garder : le saisir dans l'interface")
			}
			return a, nil
		}
		if EstChiffre(x) && x != a {
			return nil, errors.New("secret chiffré importé différent du secret actuel (ou sans secret actuel) : le saisir dans l'interface")
		}
		return x, nil
	case map[string]any:
		am, _ := actuel.(map[string]any)
		// Secret gardé (« *** » ou chiffré) d'un équipement : seulement pour
		// la même adresse, la même empreinte TLS et les mêmes serveurs de
		// secours (relecture du 21/11 : à l'import, un mot de passe UniFi ou
		// SNMP pouvait partir vers une autre machine du LAN ; SPEC § 181,
		// revue du 10/12 : le secret chiffré et la liste « secours » de
		// Leazone n'étaient pas contrôlés). Même règle que les formulaires.
		if contientSecret(x) {
			for _, k := range clesDestination {
				if !memeValeur(x[k], am[k]) {
					return nil, fmt.Errorf("secret gardé alors que « %s » change : saisir le secret dans l'interface", k)
				}
			}
		}
		for k, e := range x {
			g, err := Garder(e, am[k])
			if err != nil {
				return nil, err
			}
			x[k] = g
		}
	case []any:
		al, _ := actuel.([]any)
		for i, e := range x {
			var a any
			if i < len(al) {
				a = al[i]
			}
			// Même « machine » : c'est le même équipement, où qu'il soit dans
			// la liste. Plusieurs entrées pour la même machine (exporteurs) :
			// celle qui a aussi la même adresse.
			if em, ok := e.(map[string]any); ok && em["machine"] != nil {
				a = nil
				for _, c := range al {
					cm, ok := c.(map[string]any)
					if !ok || cm["machine"] != em["machine"] {
						continue
					}
					if a == nil || memeValeur(cm["adresse"], em["adresse"]) {
						a = c
					}
				}
			}
			g, err := Garder(e, a)
			if err != nil {
				return nil, err
			}
			x[i] = g
		}
	}
	return nouveau, nil
}

// clesDestination : champs qui disent où part le secret d'un équipement
// (UniFi, SNMP, Leazone et ses serveurs de secours, exporteurs).
var clesDestination = []string{"adresse", "empreinte", "secours"}

// contientSecret : un champ direct de m vaut « *** » ou un secret chiffré.
func contientSecret(m map[string]any) bool {
	for _, v := range m {
		if s, ok := v.(string); ok && (s == Masque || EstChiffre(s)) {
			return true
		}
	}
	return false
}

// memeValeur : même valeur JSON ; absent, nil, "" et liste vide comptent
// pareil (champ absent).
func memeValeur(a, b any) bool {
	ja, err1 := json.Marshal(vide(a))
	jb, err2 := json.Marshal(vide(b))
	return err1 == nil && err2 == nil && string(ja) == string(jb)
}

// vide : nil, "" et liste vide comptent pareil (champ absent).
func vide(v any) any {
	if l, ok := v.([]any); v == nil || ok && len(l) == 0 {
		return ""
	}
	return v
}

// Contient : un secret chiffré se trouve quelque part dans ce JSON.
func Contient(brut []byte) bool {
	var v any
	if json.Unmarshal(brut, &v) != nil {
		return false
	}
	var voir func(v any) bool
	voir = func(v any) bool {
		switch x := v.(type) {
		case string:
			return EstChiffre(x)
		case []any:
			return slices.ContainsFunc(x, voir)
		case map[string]any:
			for _, e := range x {
				if voir(e) {
					return true
				}
			}
		}
		return false
	}
	return voir(v)
}
