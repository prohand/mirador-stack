// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
)

// Coupures d'envoi sur la fiche machine (SPEC § 195) : « coupé de 14:02 à
// 14:35 (33 min) : délai dépassé vers le serveur ». Signalées par l'agent
// quand la liaison revient ; 30 jours.

// libellesCauses : texte de chaque cause du protocole (traduit à l'affichage).
var libellesCauses = map[string]string{
	protocole.CauseDNS:         "nom du serveur introuvable (DNS)",
	protocole.CauseRefus:       "connexion refusée (rien n'écoute)",
	protocole.CauseDelai:       "délai dépassé vers le serveur",
	protocole.CauseInjoignable: "réseau injoignable",
	protocole.CauseTLS:         "certificat refusé (TLS)",
	protocole.CauseProxy:       "proxy sortant injoignable ou refus du proxy",
	protocole.CauseToken:       "token refusé",
	protocole.CauseAdresse:     "adresse non autorisée",
	protocole.CauseHorloge:     "horloge de la machine trop décalée",
	protocole.CauseLimite:      "trop de requêtes (limite du serveur)",
	protocole.CauseOccupe:      "serveur occupé",
	protocole.CausePasserelle:  "reverse proxy sans réponse de mirador",
	protocole.CauseHTTP:        "réponse inattendue du serveur",
	protocole.CauseReseau:      "erreur réseau",
}

// vueCoupures : bloc de la fiche machine (nil : aucune coupure en 30 jours).
type vueCoupures struct {
	Lignes     []ligneCoupure
	Recente    bool // la dernière a fini il y a moins de 24 h (bloc ouvert)
	NbRecentes int  // finies depuis moins de 24 h (pastille de l'onglet Activité)
}

type ligneCoupure struct {
	Debut, Fin time.Time
	MemeJour   bool
	Duree      time.Duration
	Cause      string
	Echecs     int
}

// coupuresDe : coupures des 30 derniers jours (20 au plus).
func (c *Console) coupuresDe(ctx context.Context, q *req, machine int64) *vueCoupures {
	liste, err := flotte.ListerCoupures(ctx, c.db, machine, c.maintenant().Add(-30*24*time.Hour), 20)
	if err != nil || len(liste) == 0 {
		return nil
	}
	v := &vueCoupures{Recente: c.maintenant().Sub(liste[0].Fin) < 24*time.Hour}
	for _, e := range liste {
		if c.maintenant().Sub(e.Fin) < 24*time.Hour {
			v.NbRecentes++
		}
		f := fuseau.Load()
		v.Lignes = append(v.Lignes, ligneCoupure{Debut: e.Debut, Fin: e.Fin,
			MemeJour: e.Debut.In(f).Format("20060102") == e.Fin.In(f).Format("20060102"),
			Duree:    e.Fin.Sub(e.Debut), Cause: causeCoupure(q, e), Echecs: e.Echecs})
	}
	return v
}

// causeCoupure : « délai dépassé vers le serveur, puis reverse proxy sans
// réponse de mirador (HTTP 502) ».
func causeCoupure(q *req, e flotte.CoupureEnvoi) string {
	morceaux := make([]string, 0, len(e.Causes))
	for _, cause := range e.Causes {
		t := q.T(libellesCauses[cause])
		if e.HTTP != 0 && (cause == protocole.CauseHTTP || cause == protocole.CausePasserelle || cause == protocole.CauseOccupe) {
			t += " (HTTP " + strconv.Itoa(e.HTTP) + ")"
		}
		morceaux = append(morceaux, t)
	}
	if len(morceaux) == 0 {
		return q.T(libellesCauses[protocole.CauseReseau])
	}
	return strings.Join(morceaux, q.T(", puis "))
}
