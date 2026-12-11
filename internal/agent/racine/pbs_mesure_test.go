// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// Mesure (MESURE=1) : 50 groupes × 60 instantanés.
func TestMesurePBS(t *testing.T) {
	if os.Getenv("MESURE") == "" {
		t.Skip("MESURE=1 pour mesurer")
	}
	d := t.TempDir()
	base := time.Date(2026, 10, 1, 2, 0, 0, 0, time.UTC)
	for g := range 50 {
		for i := range 60 {
			dir := filepath.Join(d, "s", "vm", strconv.Itoa(100+g), base.Add(time.Duration(i)*24*time.Hour).Format("2006-01-02T15:04:05Z"))
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "index.json.blob"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	ancien := configDatastoresPBS
	t.Cleanup(func() { configDatastoresPBS = ancien })
	configDatastoresPBS = filepath.Join(d, "datastore.cfg")
	_ = os.WriteFile(configDatastoresPBS, []byte("datastore: s\n\tpath "+filepath.Join(d, "s")+"\n"), 0o600)
	var avant, apres runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&avant)
	debut := time.Now()
	ds, err := lireDatastoresPBS()
	runtime.ReadMemStats(&apres)
	if err != nil || len(ds[0].Groupes) != 50 {
		t.Fatal(err)
	}
	t.Logf("50 groupes × 60 : %s, %d Kio alloués", time.Since(debut).Round(time.Microsecond), (apres.TotalAlloc-avant.TotalAlloc)/1024)
}
