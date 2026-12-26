// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"strings"

	"mirador-stack/internal/agent/journal"
)

// Mise à l'heure de Windows (SPEC § 426), d'après ses réglages et le journal
// « System » : le service de temps y écrit quand il suit un serveur (35, 37),
// et après un jour entier sans réponse valable (36). L'état du service ne dit
// rien : sur un poste hors domaine, Windows l'arrête entre deux mises à l'heure.
// Ce fichier-ci n'appelle pas le système : testé sous Linux.

// requeteHeureWindows : événements utiles du service de temps.
const requeteHeureWindows = `*[System[Provider[@Name='Microsoft-Windows-Time-Service'] and (EventID=35 or EventID=36 or EventID=37)]]`

// reglagesHeureWindows : registre (stratégie de groupe d'abord).
type reglagesHeureWindows struct {
	Type      string // NTP, NT5DS (domaine), AllSync, NoSync
	NtpServer string // « time.windows.com,0x9 autre,0x8 »
	Desactive bool   // service W32Time désactivé
}

// releveHeureWindows : evts du plus récent au plus ancien.
func releveHeureWindows(g reglagesHeureWindows, evts []journal.EvenementCourt) releveHeure {
	r := releveHeure{Service: "w32time"}
	if g.Desactive || strings.EqualFold(g.Type, "NoSync") {
		r.EtatConnu = true // éteint exprès ou non : personne ne donne l'heure
		return r
	}
	for _, e := range evts {
		if !r.EtatConnu {
			r.EtatConnu, r.OK = true, e.ID != 36
		}
		if e.ID != 36 { // dernier serveur suivi
			r.Serveur = serveurWindows(journal.DonneesEvenement(e.XML)["TimeSource"])
			break
		}
	}
	if r.Serveur == "" && !strings.EqualFold(g.Type, "NT5DS") {
		premier, _, _ := strings.Cut(strings.TrimSpace(g.NtpServer), " ")
		r.Serveur = serveurWindows(premier)
	}
	return r
}

// serveurWindows : « time.windows.com,0x9 (ntp.m|0x9|…) » → « time.windows.com ».
func serveurWindows(s string) string {
	s, _, _ = strings.Cut(s, " (")
	s, _, _ = strings.Cut(s, ",")
	return nettoyerTexte(s, maxServeurHeure)
}
