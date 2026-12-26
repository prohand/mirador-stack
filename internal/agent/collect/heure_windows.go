// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"time"

	"golang.org/x/sys/windows/registry"

	"mirador-stack/internal/agent/journal"
)

// NewHeure : réglages du service de temps et ses derniers événements, une
// fois par heure (chercher un événement ancien relit le journal).
func NewHeure() *Heure {
	return &Heure{lire: lireHeureWindows, maintenant: time.Now, periode: time.Hour}
}

func lireHeureWindows() (releveHeure, error) {
	const service = `SYSTEM\CurrentControlSet\Services\W32Time`
	var g reglagesHeureWindows
	for _, chemin := range []string{`SOFTWARE\Policies\Microsoft\W32Time\Parameters`, service + `\Parameters`} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, chemin, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err != nil {
			continue
		}
		if g.Type == "" {
			g.Type, _, _ = k.GetStringValue("Type")
		}
		if g.NtpServer == "" {
			g.NtpServer, _, _ = k.GetStringValue("NtpServer")
		}
		k.Close()
	}
	depart, ok := nombreRegistre(service, "Start")
	g.Desactive = ok && depart == 4
	evts, err := journal.DerniersEvenementsXML("System", requeteHeureWindows, 20)
	if err != nil {
		return releveHeure{}, err
	}
	return releveHeureWindows(g, evts), nil
}
