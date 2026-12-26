// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"mirador-stack/internal/agent/metrics"
)

func TestSecondesModes(t *testing.T) {
	// 100 s de noyau dont 60 de repos, 5 de DPC et 3 d'interruptions.
	m, dpc := secondesModes(tempsCPU{Repos: 60e7, Noyau: 100e7, Utilisateur: 40e7, DPC: 5e7, Interruption: 3e7})
	attendu := [4]float64{60, 40, 32, 3}
	for i := range m {
		if math.Abs(m[i]-attendu[i]) > 1e-9 {
			t.Errorf("mode %s : %v, attendu %v", modesCPUWindows[i], m[i], attendu[i])
		}
	}
	if dpc != 5 {
		t.Errorf("softirq (DPC) : %v", dpc)
	}
	// Compteur incohérent (noyau < repos) : jamais de valeur négative.
	m, _ = secondesModes(tempsCPU{Repos: 10, Noyau: 5})
	if m[2] != 0 {
		t.Errorf("system négatif : %v", m[2])
	}
}

func TestVersionWindows(t *testing.T) {
	cas := []struct {
		maj, min, build uint32
		produit, aff    string
		rev             uint32
		release, texte  string
	}{
		{10, 0, 20348, "Windows Server 2022 Standard", "21H2", 2849, "10.0.20348", "Windows Server 2022 Standard 21H2 (20348.2849)"},
		{10, 0, 26100, "Windows 10 Pro", "24H2", 0, "10.0.26100", "Windows 11 Pro 24H2 (26100)"},
		{10, 0, 19045, "Windows 10 Pro", "22H2", 5011, "10.0.19045", "Windows 10 Pro 22H2 (19045.5011)"},
		{6, 3, 9600, "Windows Server 2012 R2\x00\x07", "", 0, "6.3.9600", "Windows Server 2012 R2 (9600)"},
	}
	for _, c := range cas {
		r, tx := versionWindows(c.maj, c.min, c.build, c.produit, c.aff, c.rev)
		if r != c.release || tx != c.texte {
			t.Errorf("%s : %q %q", c.produit, r, tx)
		}
	}
}

func TestNettoyerTexte(t *testing.T) {
	if s := nettoyerTexte("  Ethernet\t 2\n\x1b[0m ", 64); s != "Ethernet 2[0m" {
		t.Errorf("%q", s)
	}
	if s := nettoyerTexte(strings.Repeat("é", 100), 10); len(s) > 10 || !strings.HasPrefix(s, "é") {
		t.Errorf("borne : %q (%d octets)", s, len(s))
	}
}

func TestChaineUTF16(t *testing.T) {
	u := append(utf16.Encode([]rune("Wi-Fi é")), 0, 'x')
	if s := chaineUTF16(u); s != "Wi-Fi é" {
		t.Errorf("%q", s)
	}
}

func TestInterfaceGardee(t *testing.T) {
	cas := []struct {
		nom                string
		typ, statut        uint32
		materielle, filtre bool
		attendu            bool
	}{
		{"carte physique active", 6, 1, true, false, true},
		{"carte physique débranchée", 6, 2, true, false, true},
		{"Hyper-V vEthernet active", 6, 1, false, false, true},
		{"adaptateur virtuel éteint", 6, 2, false, false, false},
		{"filtre WFP", 6, 1, true, true, false},
		{"boucle locale", 24, 1, false, false, false},
		{"carte absente", 6, 6, true, false, false},
	}
	for _, c := range cas {
		if g := interfaceGardee(c.typ, c.statut, c.materielle, c.filtre); g != c.attendu {
			t.Errorf("%s : %v", c.nom, g)
		}
	}
}

func TestModeDemarrage(t *testing.T) {
	cas := []struct {
		typ                  uint32
		differe, declencheur bool
		attendu              string
	}{
		{2, false, false, "auto"},
		{2, true, false, "auto_delayed"},
		{2, true, true, "trigger"},
		{3, false, false, "manual"},
		{3, false, true, "trigger"},
		{4, false, false, "disabled"},
		{0, false, false, "boot"},
		{9, false, false, "unknown"},
	}
	for _, c := range cas {
		if m := modeDemarrage(c.typ, c.differe, c.declencheur); m != c.attendu {
			t.Errorf("%+v : %s", c, m)
		}
	}
	if etatService(4) != "running" || etatService(1) != "stopped" || etatService(42) != "unknown" {
		t.Error("etatService")
	}
}

func TestNomServiceValide(t *testing.T) {
	cas := map[string]string{
		"Spooler":            "Spooler",
		"CDPUserSvc_3c7a5":   "CDPUserSvc",
		"OneSyncSvc_1a2b3c4": "OneSyncSvc",
		"MSSQL$SQLEXPRESS":   "MSSQL$SQLEXPRESS",
		"my_service":         "my_service", // suffixe non hexadécimal : gardé
		"wuauserv_12":        "wuauserv_12",
	}
	for brut, attendu := range cas {
		if n, ok := nomServiceValide(brut); !ok || n != attendu {
			t.Errorf("%q : %q %v", brut, n, ok)
		}
	}
	for _, refus := range []string{"", "avec espace", "accentué", strings.Repeat("a", 129), "ligne\n"} {
		if _, ok := nomServiceValide(refus); ok {
			t.Errorf("%q accepté", refus)
		}
	}
	if machineGo("amd64") != "x86_64" || machineGo("arm64") != "aarch64" {
		t.Error("machineGo")
	}
}

// SPEC § 432.
func TestMaterielWindows(t *testing.T) {
	bios := map[string]string{"SystemManufacturer": "Dell Inc.", "SystemProductName": "OptiPlex 7090 ", "BaseBoardManufacturer": "Dell Inc.",
		"BaseBoardProduct": "0M5DCD", "BIOSVendor": "Dell Inc.", "BIOSVersion": "1.31.0", "BIOSReleaseDate": "07/15/2024"}
	texte := func(cle, v string) string {
		if cle == cleCPUWindows {
			return map[string]string{"ProcessorNameString": "Intel(R) Core(TM) i5-10505   CPU @ 3.20GHz", "VendorIdentifier": "GenuineIntel"}[v]
		}
		return bios[v]
	}
	nombre := func(_, v string) (uint64, bool) { return 3, v == "EnclosureType" }
	i := &Inventaire{maintenant: time.Now, registre: func() (dmi, cpu []metrics.Label) { return materielWindows(texte, nombre) }}
	b := metrics.NewBatch(4, nil)
	if err := i.Collecter(b); err != nil || len(b.Samples) != 2 {
		t.Fatalf("%v (%v)", b.Samples, err)
	}
	got := ""
	for _, s := range b.Samples {
		for _, l := range s.Labels[:s.N] {
			got += l.Name + "=" + l.Value + ";"
		}
	}
	for _, x := range []string{"sys_vendor=Dell Inc.;", "product_name=OptiPlex 7090;", "chassis_type=3;", "bios_date=07/15/2024;", "model_name=Intel(R) Core(TM) i5-10505 CPU @ 3.20GHz;"} {
		if !strings.Contains(got, x) {
			t.Errorf("%s absent de %s", x, got)
		}
	}
	rien := func(string, string) string { return "" }
	if dmi, cpu := materielWindows(rien, func(string, string) (uint64, bool) { return 0, false }); dmi != nil || cpu != nil {
		t.Errorf("%v %v", dmi, cpu)
	}
}
