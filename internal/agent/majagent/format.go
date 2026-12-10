// SPDX-License-Identifier: GPL-3.0-or-later

package majagent

// Format du binaire reçu (SPEC § 181 (revue du 10/12)).
//
// Le message signé (protocole.MessageSigne) couvre le produit, la version,
// l'architecture et l'empreinte, mais pas le système : un binaire FreeBSD
// signé « mirador-agent amd64 » était accepté par un agent Linux (son
// self-test échouait : déni de service seulement). Le message signé ne
// change pas (les versions déjà signées restent valides) : l'agent lit
// l'en-tête du binaire avant de le lancer et refuse un exécutable fait pour
// un autre système ou une autre architecture.
//
// Coût : lecture des en-têtes (quelques Kio), une fois par mise à jour.

import (
	"bytes"
	"debug/elf"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
)

// ErrFormat : binaire fait pour un autre système ou une autre architecture.
var ErrFormat = errors.New("binaire fait pour un autre système ou une autre architecture")

// machineELF : architecture Go → machine ELF, classe (32 ou 64 bits) et
// ordre des octets.
var machineELF = map[string]struct {
	machine elf.Machine
	classe  elf.Class
	ordre   elf.Data
}{
	"amd64":   {elf.EM_X86_64, elf.ELFCLASS64, elf.ELFDATA2LSB},
	"386":     {elf.EM_386, elf.ELFCLASS32, elf.ELFDATA2LSB},
	"arm64":   {elf.EM_AARCH64, elf.ELFCLASS64, elf.ELFDATA2LSB},
	"arm":     {elf.EM_ARM, elf.ELFCLASS32, elf.ELFDATA2LSB},
	"riscv64": {elf.EM_RISCV, elf.ELFCLASS64, elf.ELFDATA2LSB},
	"ppc64le": {elf.EM_PPC64, elf.ELFCLASS64, elf.ELFDATA2LSB},
	"s390x":   {elf.EM_S390, elf.ELFCLASS64, elf.ELFDATA2MSB},
	"loong64": {elf.EM_LOONGARCH, elf.ELFCLASS64, elf.ELFDATA2LSB},
}

// machinePE : architecture Go → machine PE (Windows).
var machinePE = map[string]uint16{
	"amd64": pe.IMAGE_FILE_MACHINE_AMD64,
	"386":   pe.IMAGE_FILE_MACHINE_I386,
	"arm64": pe.IMAGE_FILE_MACHINE_ARM64,
}

// VerifierFormat : le binaire est-il un exécutable pour ce système et cette
// architecture (runtime.GOOS, runtime.GOARCH) ?
func VerifierFormat(binaire []byte) error {
	return verifierFormatPour(bytes.NewReader(binaire), runtime.GOOS, runtime.GOARCH)
}

// VerifierFormatFichier : comme VerifierFormat, pour un fichier (seuls les
// en-têtes sont lus, pas le fichier entier).
func VerifierFormatFichier(chemin string) error {
	f, err := os.Open(chemin) // #nosec G304 -- binaire téléchargé et vérifié, dans le dossier de l'agent
	if err != nil {
		return err
	}
	defer f.Close()
	return verifierFormatPour(f, runtime.GOOS, runtime.GOARCH)
}

// verifierFormatPour : ELF pour linux et freebsd (OSABI : 0 « System V » ou
// 3 « Linux » sous Linux, comme les binaires Go ; 9 sous FreeBSD), PE pour
// windows ; machine, classe et ordre des octets de l'architecture.
func verifierFormatPour(r io.ReaderAt, goos, goarch string) error {
	switch goos {
	case "linux", "freebsd":
		attendu, ok := machineELF[goarch]
		if !ok {
			return fmt.Errorf("%w : architecture %s inconnue", ErrFormat, goarch)
		}
		f, err := elf.NewFile(r)
		if err != nil {
			return fmt.Errorf("%w : pas un exécutable ELF", ErrFormat)
		}
		defer f.Close()
		switch {
		case f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN:
			return fmt.Errorf("%w : ELF non exécutable (%v)", ErrFormat, f.Type)
		case f.Machine != attendu.machine || f.Class != attendu.classe || f.Data != attendu.ordre:
			return fmt.Errorf("%w : %v %v, attendu %s", ErrFormat, f.Machine, f.Class, goarch)
		case goos == "linux" && f.OSABI != elf.ELFOSABI_NONE && f.OSABI != elf.ELFOSABI_LINUX:
			return fmt.Errorf("%w : %v, attendu Linux", ErrFormat, f.OSABI)
		case goos == "freebsd" && f.OSABI != elf.ELFOSABI_FREEBSD:
			return fmt.Errorf("%w : %v, attendu FreeBSD", ErrFormat, f.OSABI)
		}
		return nil
	case "windows":
		attendu, ok := machinePE[goarch]
		if !ok {
			return fmt.Errorf("%w : architecture %s inconnue", ErrFormat, goarch)
		}
		f, err := pe.NewFile(r)
		if err != nil {
			return fmt.Errorf("%w : pas un exécutable Windows (PE)", ErrFormat)
		}
		defer f.Close()
		if f.Machine != attendu {
			return fmt.Errorf("%w : machine PE %#x, attendu %s", ErrFormat, f.Machine, goarch)
		}
		if f.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 || f.Characteristics&pe.IMAGE_FILE_DLL != 0 {
			return fmt.Errorf("%w : PE non exécutable", ErrFormat)
		}
		return nil
	}
	return fmt.Errorf("%w : système %s non pris en charge", ErrFormat, goos)
}
