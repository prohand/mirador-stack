// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Revue du 16/12, SPEC § 230.3 : la même panne, dont seul le port local
// change d'un essai à l'autre, n'est écrite qu'une fois au journal ; une
// panne différente l'est.
func TestEchecRepeteSansAdresses(t *testing.T) {
	var sortie bytes.Buffer
	p := &passage{envoyer: func(*metrics.Batch) {}, journal: slog.New(slog.NewTextHandler(&sortie, nil)), echecs: map[string]string{}}
	s := config.Sonde{Adresse: "192.0.2.9:443", Machine: "nas"}
	b := metrics.NewBatch(4, nil)
	p.noter(s, b, errors.New("read tcp 192.0.2.3:42635->192.0.2.9:443: read: connection reset by peer"))
	p.noter(s, b, errors.New("read tcp 192.0.2.3:51022->192.0.2.9:443: read: connection reset by peer"))
	if n := strings.Count(sortie.String(), "sonde de certificat en échec"); n != 1 {
		t.Fatalf("même panne écrite %d fois", n)
	}
	p.noter(s, b, errors.New("dial tcp 192.0.2.9:443: connect: connection refused"))
	p.noter(s, b, nil)
	p.noter(s, b, errors.New("dial tcp 192.0.2.9:443: connect: connection refused"))
	if n := strings.Count(sortie.String(), "sonde de certificat en échec"); n != 3 {
		t.Errorf("pannes différentes : %d lignes (attendu 3)", n)
	}
}
