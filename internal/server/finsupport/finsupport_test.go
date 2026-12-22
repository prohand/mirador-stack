// SPDX-License-Identifier: GPL-3.0-or-later

package finsupport

import (
	"testing"
	"time"
)

func TestFinSupport(t *testing.T) {
	jour := func(d time.Time) string {
		if d.IsZero() {
			return ""
		}
		return d.Format(time.DateOnly)
	}
	for _, x := range []struct {
		id, version, nom string
		proxmox          bool
		attendu          string
	}{
		{"debian", "12", "", false, "2028-06-30"},
		{"debian", "12", "", true, "2026-08-31"}, // Proxmox VE 8
		{"debian", "13", "", true, ""},           // Proxmox VE 9 : rien d'annoncé
		{"debian", "", "", false, ""},            // testing
		{"raspbian", "11", "", false, "2026-08-31"},
		{"ubuntu", "24.04", "", false, "2029-05-31"},
		{"ubuntu", "24.04", "", true, "2029-05-31"},
		{"rocky", "9.4", "", false, "2032-05-31"},
		{"alpine", "3.21.3", "", false, "2026-11-01"},
		{"centos", "8", "CentOS Linux", false, "2021-12-31"},
		{"centos", "9", "CentOS Stream", false, "2027-05-31"},
		{"arch", "", "Arch Linux", false, ""},
		{"ubuntu", "99.04", "", false, ""},
		{"", "", "", false, ""},
	} {
		if v := jour(Linux(x.id, x.version, x.nom, x.proxmox)); v != x.attendu {
			t.Errorf("%s %s (proxmox %v) : %q, attendu %q", x.id, x.version, x.proxmox, v, x.attendu)
		}
	}
	for _, x := range [][3]string{
		{"10.0.20348", "Windows Server 2022 Standard 21H2 (20348.2033)", "2031-10-14"},
		{"10.0.26100", "Windows Server 2025 Datacenter 24H2 (26100.1)", "2034-11-14"},
		{"10.0.26100", "Windows 11 Pro 24H2 (26100.2033)", "2026-10-13"},
		{"10.0.26100", "Windows 11 Enterprise 24H2 (26100.2033)", "2027-10-12"},
		{"10.0.26100", "Windows 11 Enterprise LTSC 2024 24H2 (26100.1)", ""},
		{"10.0.19045", "Windows 10 Home 22H2 (19045.1)", "2025-10-14"},
		{"10.0.99999", "Windows 12 Pro", ""},
		{"", "", ""},
	} {
		if v := jour(Windows(x[0], x[1])); v != x[2] {
			t.Errorf("%s : %q, attendu %q", x[1], v, x[2])
		}
	}
}

// Toutes les dates de la table se lisent (une faute de frappe donnerait
// « pas de date » en silence).
func TestDatesLisibles(t *testing.T) {
	voir := func(quoi, d string) {
		if _, err := time.Parse(time.DateOnly, d); err != nil {
			t.Errorf("%s : %q", quoi, d)
		}
	}
	for id, m := range linux {
		for v, d := range m {
			voir(id+" "+v, d)
		}
	}
	for _, m := range []map[string]string{centos, centosStream, proxmox, windowsServeur} {
		for v, d := range m {
			voir(v, d)
		}
	}
	for v, d := range windowsPoste {
		if d[0] != "" {
			voir(v, d[0])
		}
		voir(v, d[1])
	}
}
