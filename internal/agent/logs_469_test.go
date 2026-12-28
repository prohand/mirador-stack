// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/logs"
)

// SPEC § 469 : journal et Docker dans une seule requête, chacun avec ses
// étiquettes, lue en entier par le serveur ; gros lots : séparés.
func TestLogsUneSeuleRequete(t *testing.T) {
	cfg := config.Defaut()
	c := &chaineLogs{lot: logs.NewLot("pc", "journal", "", "", tailleLotLogs), lotDocker: logs.NewLot("pc", "docker", "", "", tailleLotLogs),
		file: envoi.NewFile(cfg.TamponLogs), journal: slog.New(slog.NewTextHandler(io.Discard, nil))}
	lire := func(lot []byte) (jobs string) {
		gz, err := gzip.NewReader(bytes.NewReader(lot)) // comme mirador-server
		if err != nil {
			t.Fatal(err)
		}
		for d := json.NewDecoder(gz); ; {
			var l struct{ Job string }
			if err := d.Decode(&l); errors.Is(err, io.EOF) {
				return jobs
			} else if err != nil {
				t.Fatal(err)
			}
			jobs += l.Job + " "
		}
	}
	c.vider()
	if n, _, _ := c.file.Etat(); n != 0 {
		t.Error("lot vide envoyé")
	}
	c.lotDocker.Ajouter(time.Now(), "b", logs.Champs{{"container", "web"}})
	c.vider()
	c.lot.Ajouter(time.Now(), "a", logs.Champs{{"unit", "ssh"}})
	c.lotDocker.Ajouter(time.Now(), "b", logs.Champs{{"container", "web"}})
	c.vider()
	if n, _, _ := c.file.Etat(); n != 2 {
		t.Fatalf("%d requêtes", n)
	}
	for _, voulu := range []string{"docker ", "journal docker "} {
		lot := c.file.Premier()
		if j := lire(lot); j != voulu {
			t.Errorf("%q, attendu %q", j, voulu)
		}
		c.file.Retirer(lot)
	}
	// Texte qui ne se compresse pas : au-delà de la taille, deux requêtes.
	brut := make([]byte, 48<<10)
	_, _ = rand.Read(brut)
	hasard := base64.StdEncoding.EncodeToString(brut)
	for i := range 4 {
		c.lot.Ajouter(time.Now(), hasard[i*16000:][:16000], logs.Champs{})
		c.lotDocker.Ajouter(time.Now(), hasard[i*16000:][:16000], logs.Champs{})
	}
	c.vider()
	if n, _, _ := c.file.Etat(); n != 2 {
		t.Errorf("gros lots : %d requêtes, 2 attendues", n)
	}
}
