// SPDX-License-Identifier: GPL-3.0-or-later

package release

import (
	"errors"
	"fmt"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
)

// Clé double, ECDSA P-384 et ML-DSA-65 (SPEC § 578) : un seul fichier et une
// seule phrase de passe, chiffré comme l'ancienne clé.

// FormatCleDouble : version du format du fichier de clé double.
const FormatCleDouble = "mirador-cle-privee-v2"

// NouvelleCleDouble crée les deux clés et renvoie le fichier chiffré.
func NouvelleCleDouble(phrase []byte) (*FichierCle, error) {
	if len([]rune(string(phrase))) < LongueurMinPhrase {
		return nil, fmt.Errorf("phrase de passe trop courte (%d caractères minimum)", LongueurMinPhrase)
	}
	k, err := signature.NouvellePrivee()
	if err != nil {
		return nil, err
	}
	secret, err := k.Secret()
	if err != nil {
		return nil, err
	}
	defer effacer(secret)
	publique, err := k.Publique()
	if err != nil {
		return nil, err
	}
	return chiffrerCle(FormatCleDouble, phrase, secret, publique)
}

// LireCleDouble déchiffre le fichier.
func LireCleDouble(brut, phrase []byte) (*signature.Privee, error) {
	secret, publique, err := dechiffrerCle(FormatCleDouble, brut, phrase)
	if err != nil {
		return nil, err
	}
	defer effacer(secret)
	k, err := signature.LireSecret(secret)
	if err != nil {
		return nil, err
	}
	if p, err := k.Publique(); err != nil || p != publique {
		return nil, ErrPhrase
	}
	return k, nil
}

// SignerDouble ajoute les signatures P-384 et ML-DSA à un manifeste déjà fait
// par Signer ou SignerImage. binaire : contrôlé contre le manifeste (nil pour
// une image Docker, dont le manifeste ne contient que l'empreinte).
func SignerDouble(k *signature.Privee, m *protocole.Manifeste, binaire []byte) error {
	if m.ProduitEffectif() == protocole.ProduitImageServeur {
		if binaire != nil {
			return errors.New("manifeste d'une image : pas de binaire attendu")
		}
	} else if err := memeBinaire(m, binaire); err != nil {
		return err
	}
	s, err := k.Signer(m.MessageSigne())
	if err != nil {
		return err
	}
	m.Signatures = s
	return nil
}
