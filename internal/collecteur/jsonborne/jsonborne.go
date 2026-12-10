// SPDX-License-Identifier: GPL-3.0-or-later

// Package jsonborne : lecture en flux de listes JSON venues d'un
// équipement du LAN (UniFi, Leazone), avec un nombre d'éléments borné.
//
// SPEC § 181 (revue du 10/12) : une réponse de 16 Mio faite de « {} »
// (5,59 millions d'éléments) gardait chaque élément avant que les bornes
// ne s'appliquent : ~2,9 Gio de tas, arrêt du collecteur (MemoryMax=120M).
// Ici, au-delà de la borne, les éléments sont lus puis jetés sans rien
// allouer pour leur contenu.
package jsonborne

import (
	"bytes"
	"encoding/json"
	"errors"
)

// ignore : valeur JSON lue (et vérifiée) par le décodeur puis jetée :
// UnmarshalJSON reçoit les octets sans copie et n'en garde rien.
type ignore struct{}

func (*ignore) UnmarshalJSON([]byte) error { return nil }

// Elements : éléments d'une liste JSON déjà ouverte (« [ » lu), jusqu'au
// « ] » compris. Les max premiers passent dans garder, un à la fois ; les
// suivants sont lus et jetés.
func Elements[T any](dec *json.Decoder, max int, garder func(T)) error {
	n := 0
	for dec.More() {
		if n >= max {
			if err := dec.Decode(&ignore{}); err != nil {
				return err
			}
			continue
		}
		var e T
		if err := dec.Decode(&e); err != nil {
			return err
		}
		n++
		garder(e)
	}
	_, err := dec.Token() // « ] »
	return err
}

// Liste : liste JSON b (ou null) décodée en gardant au plus max éléments.
// Sert aux UnmarshalJSON des champs listes (ports, températures, radios,
// interfaces, adresses) : b est la valeur déjà lue par le décodeur
// englobant, rien n'est recopié en entier.
func Liste[T any](b []byte, max int) ([]T, error) {
	b = bytes.TrimSpace(b)
	if string(b) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('[') {
		return nil, errors.New("liste JSON attendue")
	}
	var out []T
	err = Elements(dec, max, func(e T) { out = append(out, e) })
	return out, err
}
