// SPDX-License-Identifier: GPL-3.0-or-later

package majagent

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// enteteELF : en-tête ELF 64 bits minimal (sans section) d'un exécutable.
func enteteELF(osabi elf.OSABI, machine elf.Machine) []byte {
	b := make([]byte, 64)
	copy(b, elf.ELFMAG)
	b[elf.EI_CLASS] = byte(elf.ELFCLASS64)
	b[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
	b[elf.EI_VERSION] = byte(elf.EV_CURRENT)
	b[elf.EI_OSABI] = byte(osabi)
	le := binary.LittleEndian
	le.PutUint16(b[16:], uint16(elf.ET_EXEC))
	le.PutUint16(b[18:], uint16(machine))
	le.PutUint32(b[20:], uint32(elf.EV_CURRENT))
	le.PutUint16(b[52:], 64) // taille de l'en-tête
	le.PutUint16(b[54:], 56) // taille d'une entrée de programme
	le.PutUint16(b[58:], 64) // taille d'une entrée de section
	return b
}

// entetePE : en-tête DOS + COFF minimal d'un exécutable Windows.
func entetePE(machine uint16, caracteristiques uint16) []byte {
	b := make([]byte, 512) // en-têtes complétés de zéros
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x40)
	copy(b[0x40:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x44:], machine)
	binary.LittleEndian.PutUint16(b[0x44+18:], caracteristiques)
	return b
}

// SPEC § 181 (revue du 10/12) : la signature ne couvre pas le système ; le
// format du binaire est contrôlé avant de le lancer.
func TestVerifierFormat(t *testing.T) {
	bon := func(b []byte, goos, goarch string) error { return verifierFormatPour(bytes.NewReader(b), goos, goarch) }
	cas := []struct {
		nom          string
		binaire      []byte
		goos, goarch string
		ok           bool
	}{
		{"linux amd64 (Go : OSABI System V)", enteteELF(elf.ELFOSABI_NONE, elf.EM_X86_64), "linux", "amd64", true},
		{"linux amd64 (OSABI Linux)", enteteELF(elf.ELFOSABI_LINUX, elf.EM_X86_64), "linux", "amd64", true},
		{"freebsd amd64", enteteELF(elf.ELFOSABI_FREEBSD, elf.EM_X86_64), "freebsd", "amd64", true},
		{"freebsd arm64", enteteELF(elf.ELFOSABI_FREEBSD, elf.EM_AARCH64), "freebsd", "arm64", true},
		{"binaire FreeBSD sur Linux", enteteELF(elf.ELFOSABI_FREEBSD, elf.EM_X86_64), "linux", "amd64", false},
		{"binaire Linux sur FreeBSD", enteteELF(elf.ELFOSABI_NONE, elf.EM_X86_64), "freebsd", "amd64", false},
		{"arm64 sur amd64", enteteELF(elf.ELFOSABI_NONE, elf.EM_AARCH64), "linux", "amd64", false},
		{"64 bits sur arm (32 bits)", enteteELF(elf.ELFOSABI_NONE, elf.EM_ARM), "linux", "arm", false},
		{"windows amd64", entetePE(0x8664, 0x0002|0x0020), "windows", "amd64", true},
		{"DLL windows", entetePE(0x8664, 0x0002|0x2000), "windows", "amd64", false},
		{"windows arm64 sur amd64", entetePE(0xaa64, 0x0002), "windows", "amd64", false},
		{"ELF sur Windows", enteteELF(elf.ELFOSABI_NONE, elf.EM_X86_64), "windows", "amd64", false},
		{"PE sur Linux", entetePE(0x8664, 0x0002), "linux", "amd64", false},
		{"texte", []byte("#!/bin/sh\necho pirate\n"), "linux", "amd64", false},
		{"système inconnu", enteteELF(elf.ELFOSABI_NONE, elf.EM_X86_64), "plan9", "amd64", false},
	}
	for _, c := range cas {
		err := bon(c.binaire, c.goos, c.goarch)
		if (err == nil) != c.ok || (err != nil && !errors.Is(err, ErrFormat)) {
			t.Errorf("%s : %v", c.nom, err)
		}
	}
}

// Le binaire de ce test (vrai exécutable du système) est accepté ; le même,
// marqué FreeBSD (Linux) ou Linux (FreeBSD), est refusé.
func TestVerifierFormatVraiBinaire(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "freebsd" {
		t.Skip("ELF seulement")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	if err := VerifierFormatFichier(exe); err != nil {
		t.Fatalf("vrai binaire refusé : %v", err)
	}
	b, err := os.ReadFile(exe) // #nosec G304 -- binaire du test
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		b[elf.EI_OSABI] = byte(elf.ELFOSABI_FREEBSD)
	} else {
		b[elf.EI_OSABI] = byte(elf.ELFOSABI_NONE)
	}
	if err := VerifierFormat(b); !errors.Is(err, ErrFormat) {
		t.Errorf("binaire d'un autre système accepté : %v", err)
	}
}

// Le self-test de NewInstallateur ne lance pas un binaire d'un autre
// système : refusé avant exec.
func TestSelfTestRefuseAutreSysteme(t *testing.T) {
	d := t.TempDir()
	chemin := filepath.Join(d, "nouveau")
	osabi := elf.ELFOSABI_FREEBSD
	if runtime.GOOS == "freebsd" {
		osabi = elf.ELFOSABI_NONE
	}
	if err := os.WriteFile(chemin, enteteELF(osabi, elf.EM_X86_64), 0o755); err != nil { // #nosec G306 -- test
		t.Fatal(err)
	}
	if err := NewInstallateur(d, "/inutile").SelfTest(context.Background(), chemin); !errors.Is(err, ErrFormat) {
		t.Errorf("self-test d'un binaire d'un autre système : %v", err)
	}
}
