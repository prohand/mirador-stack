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
// (SNMP), NUT (SPEC § 436) ou carte réseau de l'onduleur (SPEC § 437). avant : moment où il répondait encore ; rien à
// ce moment-là non plus, c'est une mesure inconnue de mirador.
// Lecture impossible : « absent », le retour du courant n'est pas annoncé à
// tort et l'état est relu 30 s plus tard.
func etatOnduleur(ctx context.Context, l lecteurInstant, machine string, avant, t time.Time) notif.EtatOnduleur {
	i := "instance=" + strconv.Quote(machine)
	present := `{__name__=~"upsInfoStatus|network_ups_tools_ups_status|mirador_onduleur_source",` + i + `}`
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
	for _, e := range ech {
		if e.Etiquettes.Get("__name__") == "mirador_onduleur_source" {
			switch e.Valeur {
			case 5:
				return notif.OnduleurBatterie
			case 2: // sortie coupée, batterie vide : il attend le courant
				return notif.OnduleurAbsent
			}
			return notif.OnduleurSecteur
		}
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
