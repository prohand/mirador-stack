// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"log/slog"

	"mirador-stack/internal/agent/checks"
	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/agent/config"
)

// Collecteurs renvoie la liste des collecteurs Windows (SPEC § 168) :
// mêmes noms de métriques que sous Linux (node_*) pour que les tableaux de
// bord et les règles servent aux deux, plus l'état des services.
func Collecteurs(cfg config.Agent, journal *slog.Logger) []collect.Collecteur {
	liste := []collect.Collecteur{
		collect.NewCPUWindows(),
		collect.NewMemoireWindows(),
		collect.NewVolumesWindows(),
		collect.NewReseauWindows(),
		collect.NewUname(),
		collect.NewInventaireWindows(), // fabricant, modèle, BIOS, processeur (SPEC § 432)
		collect.NewServicesWindows(),
		collect.NewProtectionWindows(), // antivirus, disque chiffré (SPEC § 399)
		collect.NewHeure(),             // mise à l'heure (NTP), serveur de temps (SPEC § 426)
	}
	// Hyper-V (SPEC § 214.8) : seulement si le rôle est installé.
	if collect.HyperVPresent() {
		liste = append(liste, collect.NewHyperV())
	}
	// Sauvegardes Windows Server Backup et Veeam Agent, lues dans leur
	// journal d'événements (SPEC § 236) : rien si l'outil n'est pas installé,
	// ni si le module Sauvegardes est décoché sur le serveur (§ 236.9).
	if !cfg.SansSauvegardes {
		liste = append(liste, collect.NewSauvegardesWindows(journal))
	}
	// Checks des modèles : ceux que Windows ne permet pas sont ignorés
	// (config.TypesCheckImpossibles).
	if cfg.ChecksActifs && len(cfg.Checks) > 0 {
		o := checks.Options{SansContient: !cfg.ChecksContient, Journal: journal, Docker: cfg.Docker}
		if cfg.Serveur != "" {
			o.FichierContient = checks.FichierContient(cfg.FichierConfigDistante)
		}
		liste = append(liste, checks.NouveauAvec(cfg.Checks, cfg.RacineProc, o))
	}
	return liste
}
