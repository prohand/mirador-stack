// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"time"

	"golang.org/x/sys/windows/registry"

	"mirador-stack/internal/agent/metrics"
)

// NewInventaireWindows : voir inventaire_windows_commun.go.
func NewInventaireWindows() *Inventaire {
	return &Inventaire{maintenant: time.Now, registre: func() (dmi, cpu []metrics.Label) { return materielWindows(texteRegistre, nombreRegistre) }}
}

func texteRegistre(cle, valeur string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cle, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue(valeur)
	return s
}
