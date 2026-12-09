// SPDX-License-Identifier: GPL-3.0-or-later

package journal

import (
	"log/slog"
	"regexp"
	"time"
)

// Entree : une ligne du journal, réduite aux champs utiles.
type Entree struct {
	Temps     time.Time
	Message   string
	Priorite  int    // 0 (emerg) à 7 (debug)
	Unite     string // _SYSTEMD_UNIT
	Ident     string // SYSLOG_IDENTIFIER
	Transport string // _TRANSPORT (kernel, syslog, journal, stdout…)
	Curseur   string
}

// Niveaux syslog, dans l'ordre des priorités (même nommage qu'Alloy).
var niveaux = [8]string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}

// Niveau renvoie le nom du niveau (étiquette « level »).
func (e *Entree) Niveau() string {
	if e.Priorite >= 0 && e.Priorite < len(niveaux) {
		return niveaux[e.Priorite]
	}
	return ""
}

// Options du lecteur.
type Options struct {
	FichierCurseur string        // ex. /var/lib/mirador-agent/journal.cursor
	AgeMax         time.Duration // reprise au plus 12 h en arrière (comme Alloy)
	Journal        *slog.Logger
	// Commande : remplacée seulement dans les tests. En production :
	// /usr/bin/journalctl avec les options de argumentsJournalctl.
	Commande string
}

// Un curseur journald ressemble à « s=…;i=…;b=…;m=…;t=…;x=… » ; celui des
// journaux Windows à « System=123;Application=45 ».
var reCurseur = regexp.MustCompile(`^[A-Za-z0-9=;_-]{1,512}$`)

func curseurValide(c string) bool { return reCurseur.MatchString(c) }
