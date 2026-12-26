// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"strconv"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// lecteurInstant : requête PromQL à un instant.
type lecteurInstant interface {
	Instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error)
}

// etatOnduleur : état de l'onduleur relevé pour une machine, NAS Synology
// (SNMP) ou NUT (SPEC § 436). avant : moment où il répondait encore ; rien à
// ce moment-là non plus, c'est une mesure inconnue de mirador.
// Lecture impossible : « absent », le retour du courant n'est pas annoncé à
// tort et l'état est relu 30 s plus tard.
func etatOnduleur(ctx context.Context, l lecteurInstant, machine string, avant, t time.Time) notif.EtatOnduleur {
	i := "instance=" + strconv.Quote(machine)
	present := `{__name__=~"upsInfoStatus|network_ups_tools_ups_status",` + i + `}`
	ech, err := l.Instant(ctx, present, t)
	if err != nil {
		return notif.OnduleurAbsent
	}
	if len(ech) == 0 {
		if ech, err = l.Instant(ctx, present, avant); err == nil && len(ech) == 0 {
			return notif.OnduleurInconnu
		}
		return notif.OnduleurAbsent
	}
	ech, err = l.Instant(ctx, `upsInfoStatus{upsInfoStatus=~"OB.*",`+i+`} == 1 or network_ups_tools_ups_status{flag="OB",`+i+`} == 1`, t)
	switch {
	case err != nil:
		return notif.OnduleurAbsent
	case len(ech) > 0:
		return notif.OnduleurBatterie
	}
	return notif.OnduleurSecteur
}
