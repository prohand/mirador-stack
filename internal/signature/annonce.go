// SPDX-License-Identifier: GPL-3.0-or-later

package signature

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
)

// Annonce : document « nouvelle clé » (SPEC § 579). La clé Ed25519 actuelle y
// signe la clé double qui la remplace. Le serveur ne fait que le transporter :
// il ne peut pas en fabriquer un.
type Annonce struct {
	Cle       string `json:"cle"`       // « mirador2:… »
	Signature string `json:"signature"` // Ed25519, base64, sur messageAnnonce
}

// TailleMaxAnnonce : un document en fait environ 2 900.
const TailleMaxAnnonce = 4 << 10

// ErrAnnonce : document illisible, ou signé par une autre clé.
var ErrAnnonce = errors.New("document de nouvelle clé illisible, ou signé par une clé inconnue")

// messageAnnonce : octets signés. La première ligne ne peut pas être celle
// d'un manifeste de version (un nom de produit) : l'un ne passe jamais pour
// l'autre.
func messageAnnonce(cle string) []byte { return []byte("mirador-nouvelle-cle-v1\n" + cle + "\n") }

// SignerAnnonce : fait par mirador-release, avec la clé actuelle.
func SignerAnnonce(priv ed25519.PrivateKey, cle string) (*Annonce, error) {
	if _, err := LirePublique(cle); err != nil {
		return nil, err
	}
	return &Annonce{Cle: cle, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, messageAnnonce(cle)))}, nil
}

// LireAnnonce lit un document ; sa signature reste à vérifier.
func LireAnnonce(brut []byte) (*Annonce, error) {
	var a Annonce
	dec := json.NewDecoder(bytes.NewReader(brut))
	dec.DisallowUnknownFields()
	if len(brut) > TailleMaxAnnonce || dec.Decode(&a) != nil {
		return nil, ErrAnnonce
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrAnnonce
	}
	return &a, nil
}

// Verifier : clé annoncée valable, document signé par une des clés actuelles.
func (a *Annonce) Verifier(actuelles []ed25519.PublicKey) (*Publique, error) {
	p, err := LirePublique(a.Cle)
	if err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(a.Signature)
	if err != nil {
		return nil, ErrAnnonce
	}
	for _, k := range actuelles {
		if ed25519.Verify(k, messageAnnonce(a.Cle), sig) {
			return p, nil
		}
	}
	return nil, ErrAnnonce
}
