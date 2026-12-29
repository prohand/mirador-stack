// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import "strings"

// fluxConsole : pages de mirador que le navigateur garde ouvertes pour être
// tenu au courant (mises à jour toutes seules, écrans « en direct »). Leur
// durée est celle de la visite, pas un temps de réponse (SPEC § 542). La
// console vérifie que la liste est complète (TestFluxConsole).
var fluxConsole = map[string]bool{
	"/changes": true, "/logs/stream": true, "/blocked-flows/live": true, "/bandwidth/live": true, "/containers/live": true,
	"/web-traffic/live": true, "/web-traffic/requests/live": true, "/cybersecurity/live/stream": true,
}

// FluxConsole : ce chemin est-il un flux « en direct » de mirador ?
func FluxConsole(chemin string) bool {
	if fluxConsole[chemin] {
		return true
	}
	m, ok := strings.CutPrefix(chemin, "/machines/")
	m, direct := strings.CutSuffix(m, "/live")
	return ok && direct && m != "" && !strings.Contains(m, "/")
}
