// SPDX-License-Identifier: GPL-3.0-or-later

// Package totp : code à 6 chiffres de la double authentification (RFC 6238,
// pas de 30 s). À part pour servir au serveur (comptes de l'interface) et au
// collecteur (connexion à un NAS Synology, SPEC § 628) sans que le second
// embarque le reste de la gestion des comptes.
package totp

import (
	"crypto/hmac"
	"crypto/sha1" // #nosec G505 -- TOTP (RFC 6238) : SHA-1 est l'algorithme que toutes les applications comprennent ; HMAC-SHA1 reste sûr
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Pas : durée de validité d'un code, en secondes ; Chiffres : sa longueur.
const (
	Pas      = 30
	Chiffres = 6
)

// Base32 : écriture des clés (sans « = » à la fin).
var Base32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// Normaliser : clé telle que les applications l'affichent (« abcd efgh »,
// tirets, « = » à la fin) ramenée à sa forme de base.
func Normaliser(cle string) string {
	return strings.TrimRight(strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(cle))), "=")
}

// Verifier : la clé est-elle lisible ? (10 octets au moins.)
func Verifier(cle string) error {
	b, err := Base32.DecodeString(Normaliser(cle))
	if err != nil || len(b) < 10 {
		return errors.New("clé 2FA illisible : lettres A à Z et chiffres 2 à 7 attendus")
	}
	return nil
}

// Code : code d'un pas donné.
func Code(cle string, pas int64) (string, error) {
	k, err := Base32.DecodeString(Normaliser(cle))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(pas)) // #nosec G115 -- pas toujours positif (heure Unix / 30)
	h := hmac.New(sha1.New, k)
	h.Write(msg[:])
	s := h.Sum(nil)
	o := s[len(s)-1] & 0x0f
	v := binary.BigEndian.Uint32(s[o:o+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000), nil
}

// A : code valable à l'instant t.
func A(cle string, t time.Time) (string, error) { return Code(cle, t.Unix()/Pas) }
