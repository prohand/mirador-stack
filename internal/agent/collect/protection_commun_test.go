// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"encoding/binary"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

func TestProtectionWindows(t *testing.T) {
	for _, x := range []struct {
		nom string
		r   releveProtection
		ok  float64 // -1 : rien envoyé
	}{
		{"Windows 11, antivirus d'une autre marque", releveProtection{Centre: 0}, 1},
		{"Windows 11, antivirus coupé", releveProtection{Centre: 2, Defender: true}, 0},
		{"Windows 11, en pause", releveProtection{Centre: 3, Defender: true}, 0},
		{"pas surveillé", releveProtection{Centre: 1}, -1},
		{"serveur, Defender en marche", releveProtection{Centre: -1, Defender: true}, 1},
		{"serveur, temps réel coupé", releveProtection{Centre: -1, Defender: true, TempsReelCoupe: true}, 0},
		{"serveur, rien", releveProtection{Centre: -1}, 0},
	} {
		x.r.Signatures, x.r.Chiffre = 1000, -1
		b := metrics.NewBatch(8, nil)
		x.r.ajouter(b)
		vu, sign := -1.0, false
		for _, s := range b.Samples {
			switch s.Name {
			case "mirador_windows_antivirus_ok":
				vu = s.Value
			case "mirador_windows_antivirus_signatures_timestamp_seconds":
				sign = true
			case "mirador_windows_disque_chiffre":
				t.Errorf("%s : disque inconnu envoyé", x.nom)
			}
		}
		if vu != x.ok || sign != x.r.Defender {
			t.Errorf("%s : %v, signatures %v", x.nom, vu, sign)
		}
	}
	b := metrics.NewBatch(8, nil)
	releveProtection{Centre: 1, Chiffre: 0}.ajouter(b)
	if b.Len() != 1 || b.Samples[0].Name != "mirador_windows_disque_chiffre" || b.Samples[0].Value != 0 {
		t.Errorf("disque pas chiffré : %+v", b.Samples)
	}
}

func TestDateFichier(t *testing.T) {
	d := time.Date(2026, 12, 26, 8, 30, 0, 0, time.UTC)
	b := binary.LittleEndian.AppendUint64(nil, uint64(d.Unix()+11644473600)*10_000_000)
	if v := dateFichier(b); v != d.Unix() {
		t.Errorf("date : %d", v)
	}
	for _, x := range [][]byte{nil, {1}, make([]byte, 8), {255, 255, 255, 255, 255, 255, 255, 255}} {
		if v := dateFichier(x); v != 0 {
			t.Errorf("%v : %d", x, v)
		}
	}
}

func TestIdImage(t *testing.T) {
	h := "846446f1570e732233d3026bfa80b922f2b2dee4a2bc9f0bf57825171ef9bd49"
	for in, out := range map[string]string{"sha256:" + h: "sha256:" + h, h: "sha256:" + h, "": "", "nginx:latest": "", "sha256:zz": ""} {
		if v := idImage(in); v != out {
			t.Errorf("%q : %q", in, v)
		}
	}
}
