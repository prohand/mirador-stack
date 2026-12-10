// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"log/slog"

	"mirador-stack/internal/agent/checks"
	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/agent/config"
)

// Collecteurs renvoie la liste des collecteurs FreeBSD (SPEC § 175) : mêmes
// noms de métriques que sous Linux (node_*), lus par sysctl et getfsstat.
func Collecteurs(cfg config.Agent, journal *slog.Logger) []collect.Collecteur {
	liste := []collect.Collecteur{
		collect.NewCPUFreeBSD(),
		collect.NewMemoireFreeBSD(),
		collect.NewVolumesFreeBSD(cfg.ExclureMontages, cfg.ExclureTypesFS, cfg.IgnorerMontages...),
		collect.NewReseauFreeBSD(cfg.ExclureInterfaces, cfg.IgnorerInterfaces...),
		collect.NewUname(),
	}
	// Checks des modèles (HTTP, TCP, certificat, fichier…) : ceux qui lisent
	// /proc (processus) répondent « en erreur » sous FreeBSD.
	if cfg.ChecksActifs && len(cfg.Checks) > 0 {
		o := checks.Options{SansContient: !cfg.ChecksContient, Journal: journal, Docker: cfg.Docker}
		if cfg.Serveur != "" {
			o.FichierContient = checks.FichierContient(cfg.FichierConfigDistante)
		}
		liste = append(liste, checks.NouveauAvec(cfg.Checks, cfg.RacineProc, o))
	}
	return liste
}
