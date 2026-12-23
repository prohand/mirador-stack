// SPDX-License-Identifier: GPL-3.0-or-later

package entrants

import (
	"context"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

// Mesures (SPEC § 256) : décodage seul, puis décodage + écriture en base.
func BenchmarkDecoderKuma(b *testing.B) {
	corps := []byte(`{"heartbeat":{"status":0,"msg":"délai dépassé"},"monitor":{"id":4,"name":"nas · HTTPS"},"msg":"x"}`)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Decoder(FormatUptimeKuma, corps); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppliquer(b *testing.B) {
	ctx := context.Background()
	db, err := base.Ouvrir(b.TempDir() + "/m.db")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, b.TempDir()); err != nil {
		b.Fatal(err)
	}
	t := time.Unix(1_800_000_000, 0)
	id, _, err := Creer(ctx, db, Webhook{Nom: "k", Format: FormatUptimeKuma, Gravite: "critical", FinAuto: time.Hour, Actif: true}, "x", t)
	if err != nil {
		b.Fatal(err)
	}
	w, _ := Lire(ctx, db, id)
	corps := []byte(`{"heartbeat":{"status":0,"msg":"délai dépassé"},"monitor":{"id":4,"name":"nas · HTTPS"},"msg":"x"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ms, _ := Decoder(FormatUptimeKuma, corps)
		if _, _, err := Appliquer(ctx, db, w, ms, t.Add(time.Duration(i)*time.Second), nil); err != nil {
			b.Fatal(err)
		}
	}
}
