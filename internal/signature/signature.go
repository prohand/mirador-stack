// SPDX-License-Identifier: GPL-3.0-or-later

// Package signature : nouvelle signature des mises à jour (SPEC § 577 et 578).
//
// Une clé « double » réunit une clé ECDSA P-384 et une clé ML-DSA-65. Les
// deux signatures sont exigées ensemble : ML-DSA résiste à un ordinateur
// quantique, P-384 est éprouvée et se vérifie partout avec openssl. Casser
// l'une des deux ne suffit pas pour fabriquer une mise à jour.
//
// Elle remplacera la clé Ed25519 avant fin 2027. Jusque-là, une machine sans
// clé double continue avec Ed25519 seul.
package signature

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Prefixe d'une clé publique double, écrite en une ligne : le préfixe, puis en
// base64 le point P-384 (97 octets) suivi de la clé ML-DSA-65 (1 952 octets).
const Prefixe = "mirador2:"

const (
	taillePoint  = 97 // point P-384 non compressé
	tailleScalar = 48 // clé privée P-384
	// TailleSecret : clé privée P-384 puis graine ML-DSA.
	TailleSecret = tailleScalar + mldsa.PrivateKeySize
	// TailleMaxFichier : un fichier de signatures en fait environ 4 600.
	TailleMaxFichier = 8 << 10
	// Suffixe du fichier de signatures, à côté du binaire ou de l'image. À part
	// du manifeste : les versions d'avant y refusent un champ inconnu.
	Suffixe = ".signatures.json"
)

var (
	ErrCle     = errors.New("clé publique double invalide")
	ErrFichier = errors.New("fichier de signatures illisible")
	ErrAbsente = errors.New("signature P-384 et ML-DSA absente, exigée par la clé de cette machine")
	ErrFausse  = errors.New("signature P-384 ou ML-DSA invalide")
)

// Signatures : les deux signatures d'un même message, en base64.
type Signatures struct {
	P384    string `json:"p384"`    // ECDSA sur SHA-384, forme DER
	MLDSA65 string `json:"mldsa65"` // ML-DSA-65, message direct, sans contexte
}

// Lire un fichier de signatures. La forme est vérifiée, pas les signatures.
func Lire(brut []byte) (*Signatures, error) {
	if len(brut) > TailleMaxFichier {
		return nil, ErrFichier
	}
	var s Signatures
	dec := json.NewDecoder(bytes.NewReader(brut))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, ErrFichier
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrFichier
	}
	if _, _, err := s.octets(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *Signatures) octets() (p384, ml []byte, err error) {
	p384, err1 := base64.StdEncoding.DecodeString(s.P384)
	ml, err2 := base64.StdEncoding.DecodeString(s.MLDSA65)
	if err1 != nil || err2 != nil || len(p384) == 0 || len(p384) > 110 || len(ml) != mldsa.MLDSA65().SignatureSize() {
		return nil, nil, ErrFichier
	}
	return p384, ml, nil
}

// Publique : clé publique double.
type Publique struct {
	p384 *ecdsa.PublicKey
	ml   *mldsa.PublicKey
}

// EstDouble : cette clé écrite est une clé double (sinon, Ed25519).
func EstDouble(cle string) bool { return strings.HasPrefix(cle, Prefixe) }

// LirePublique lit une clé « mirador2:… ».
func LirePublique(cle string) (*Publique, error) {
	b, err := Octets(cle)
	if err != nil || !EstDouble(cle) || len(b) != taillePoint+mldsa.MLDSA65().PublicKeySize() {
		return nil, ErrCle
	}
	p, err := ecdsa.ParseUncompressedPublicKey(elliptic.P384(), b[:taillePoint])
	if err != nil {
		return nil, ErrCle
	}
	m, err := mldsa.NewPublicKey(mldsa.MLDSA65(), b[taillePoint:])
	if err != nil {
		return nil, ErrCle
	}
	return &Publique{p, m}, nil
}

// Octets d'une clé publique écrite, ancienne ou double (pour son empreinte).
func Octets(cle string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(cle), Prefixe))
}

// Verifier : les DEUX signatures du message sont bonnes.
func (p *Publique) Verifier(message []byte, s *Signatures) error {
	if s == nil {
		return ErrAbsente
	}
	sP, sM, err := s.octets()
	if err != nil {
		return err
	}
	h := sha512.Sum384(message)
	if !ecdsa.VerifyASN1(p.p384, h[:], sP) || mldsa.Verify(p.ml, message, sM, nil) != nil {
		return ErrFausse
	}
	return nil
}

// Privee : clé privée double. N'existe que dans mirador-release.
type Privee struct {
	p384 *ecdsa.PrivateKey
	ml   *mldsa.PrivateKey
}

// NouvellePrivee : deux clés tirées au hasard, l'une ne dit rien de l'autre.
func NouvellePrivee() (*Privee, error) {
	p, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, err
	}
	m, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, err
	}
	return &Privee{p, m}, nil
}

// Secret : octets à chiffrer avant de les écrire (TailleSecret).
func (k *Privee) Secret() ([]byte, error) {
	b, err := k.p384.Bytes()
	if err != nil {
		return nil, err
	}
	return append(b, k.ml.Bytes()...), nil
}

// LireSecret : l'inverse de Secret.
func LireSecret(b []byte) (*Privee, error) {
	if len(b) != TailleSecret {
		return nil, errors.New("clé privée double abîmée")
	}
	p, err := ecdsa.ParseRawPrivateKey(elliptic.P384(), b[:tailleScalar])
	if err != nil {
		return nil, err
	}
	m, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), b[tailleScalar:])
	if err != nil {
		return nil, err
	}
	return &Privee{p, m}, nil
}

// Publique : la clé publique, écrite (« mirador2:… »).
func (k *Privee) Publique() (string, error) {
	b, err := k.p384.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	return Prefixe + base64.StdEncoding.EncodeToString(append(b, k.ml.PublicKey().Bytes()...)), nil
}

// Signer le message avec les deux clés.
func (k *Privee) Signer(message []byte) (*Signatures, error) {
	h := sha512.Sum384(message)
	sP, err := ecdsa.SignASN1(rand.Reader, k.p384, h[:])
	if err != nil {
		return nil, err
	}
	sM, err := k.ml.Sign(nil, message, nil)
	if err != nil {
		return nil, err
	}
	return &Signatures{P384: base64.StdEncoding.EncodeToString(sP), MLDSA65: base64.StdEncoding.EncodeToString(sM)}, nil
}
