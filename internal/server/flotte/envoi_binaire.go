// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"io"
	"net/http"
	"time"
)

// Envoi d'un binaire (SPEC § 317) : chaque morceau doit partir à temps, soit
// ~15 Ko/s au moins. Avant : 10 min pour tout, même si rien n'avançait ; une
// place de téléchargement restait prise pour rien.
const (
	morceauBinaire = 512 << 10
	delaiMorceau   = 35 * time.Second
)

func envoyerBinaire(w http.ResponseWriter, r io.Reader) error {
	rc := http.NewResponseController(w)
	for {
		_ = rc.SetWriteDeadline(time.Now().Add(delaiMorceau))
		if _, err := io.CopyN(w, r, morceauBinaire); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		_ = rc.Flush()
	}
}
