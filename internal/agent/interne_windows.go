// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// compteursMemoire : PROCESS_MEMORY_COUNTERS (psapi.h).
type compteursMemoire struct {
	Taille                           uint32
	DefautsPage                      uint32
	PicEnsemble                      uintptr // PeakWorkingSetSize
	Ensemble                         uintptr // WorkingSetSize : la mémoire résidente
	_, _, _, _                       uintptr // quotas de pool
	FichierPagination, PicPagination uintptr
}

var procMemoireProcessus = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

func lireMemoire() (compteursMemoire, bool) {
	var c compteursMemoire
	c.Taille = uint32(unsafe.Sizeof(c))
	if procMemoireProcessus.Find() != nil {
		return c, false
	}
	r, _, _ := procMemoireProcessus.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&c)), uintptr(c.Taille))
	return c, r != 0
}

// rss : mémoire résidente (« working set ») de l'agent ; faux si la
// lecture échoue (rien n'est alors envoyé, revue du 16/12).
func (i *interne) rss() (float64, bool) {
	c, ok := lireMemoire()
	return float64(c.Ensemble), ok
}

// consommation : temps CPU (s) et pic de mémoire résidente (octets) de l'agent.
func consommation() (cpu, pic float64, ok bool) {
	var creation, fin, noyau, utilisateur windows.Filetime
	if windows.GetProcessTimes(windows.CurrentProcess(), &creation, &fin, &noyau, &utilisateur) != nil {
		return 0, 0, false
	}
	// Filetime : unités de 100 ns.
	cent := func(f windows.Filetime) float64 {
		return float64(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) / 1e7
	}
	c, _ := lireMemoire()
	return cent(noyau) + cent(utilisateur), float64(c.PicEnsemble), true
}
