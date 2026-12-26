// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package agent

import (
	"log/slog"

	"mirador-stack/internal/agent/checks"
	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/logs"
	"mirador-stack/internal/agent/webtrafic"
)

// Collecteurs renvoie la liste des collecteurs selon la configuration.
func Collecteurs(cfg config.Agent, journal *slog.Logger) []collect.Collecteur {
	// Conteneur : /proc/vmstat est celui de l'hôte entier ; processus tués
	// faute de mémoire comptés dans son cgroup (revue du 25/12).
	vmstat := collect.NewVMStat(cfg.RacineProc)
	if collect.Conteneur() != "" {
		vmstat = collect.NewVMStatConteneur(cfg.RacineProc, cfg.RacineSys)
	}
	liste := []collect.Collecteur{
		collect.NewCPU(cfg.RacineProc),
		collect.NewCharge(cfg.RacineProc, cfg.RacineSys, collect.Conteneur() != ""),
		collect.NewMemoire(cfg.RacineProc),
		vmstat,
		collect.NewPression(cfg.RacineProc),
		collect.NewDisques(cfg.RacineProc, cfg.ExclureDisques, cfg.IgnorerDisques...),
		// Suivi de connexions et descripteurs de fichiers (revue du 29/11) ;
		// dans un conteneur, file-nr (celui de l'hôte) est ignoré (SPEC § 125).
		collect.NewNoyau(cfg.RacineProc, collect.Conteneur() != ""),
		collect.NewReseau(cfg.RacineProc, cfg.ExclureInterfaces, cfg.IgnorerInterfaces...),
		collect.NewSystemesFichiers(cfg.RacineProc, cfg.ExclureMontages, cfg.ExclureTypesFS, cfg.ExclureTypesFSDistant, cfg.IgnorerMontages...),
		collect.NewUname(),
		// Inventaire (SPEC § 248.3) : modèle, carte mère, BIOS, système,
		// processeur ; relu une fois par heure. Dans un conteneur, /etc est
		// celui du conteneur : os-release n'est pas lu.
		collect.NewInventaire(cfg.RacineSys, cfg.RacineProc, "/etc", collect.Conteneur() != ""),
		// Adresses et ports ouverts : sondes proposées dans l'interface (SPEC § 60).
		ecoutes(cfg),
		// Processus les plus gourmands, chaque minute : « cause probable » des alertes (SPEC § 98).
		collect.NewProcessus(cfg.RacineProc),
	}
	// Voisins ARP / NDP (IPAM, SPEC § 163) : seulement si le serveur l'a
	// demandé ; au rythme des adresses (5 min).
	if cfg.IpamVoisins {
		liste = append(liste, collect.NewVoisins(cfg.RacineProc))
	}
	// Baux du serveur DHCP local (IPAM sans Leazone, SPEC § 167) : seulement
	// si le serveur l'a demandé ; rien n'est envoyé sans fichier de baux.
	if cfg.IpamDhcp {
		liste = append(liste, collect.NewBauxDHCP("/"))
	}
	// Matériel (capteurs, ventilateurs, ZFS, RAID logiciel) : pas dans un
	// conteneur, où /sys et /proc montrent celui de l'hôte (SPEC § 125).
	if collect.Conteneur() == "" {
		// Ventilateurs, ZFS, RAID logiciel : envoyés s'ils sont activés,
		// sinon seulement signalés à l'interface (SPEC.md § 19).
		liste = append(liste, collect.NewMateriel(cfg.RacineSys, cfg.RacineProc, cfg.Ventilateurs, cfg.ZFS, cfg.Mdraid))
		if cfg.Temperatures {
			liste = append(liste, collect.NewTemperatures(cfg.RacineSys))
		}
	} else if journal != nil {
		journal.Info("agent dans un conteneur : capteurs, ventilateurs, ZFS et RAID de l'hôte ignorés", "conteneur", collect.Conteneur())
	}
	// Résultats de l'assistant root (pare-feu, SMART, certificats) : rien
	// n'est envoyé tant que l'assistant n'a pas écrit son fichier.
	r := collect.NewRacine(cfg.FichierRoot)
	r.Sys = cfg.RacineSys // température des NVMe en direct (SPEC § 296)
	r.SansPareFeu, r.SansSmart, r.SansCertificats = !cfg.EnvoyerPareFeu, !cfg.EnvoyerSmart, !cfg.EnvoyerCertificats
	// Nœud Proxmox : consommation des invités lue dans les cgroups (SPEC.md § 23.7).
	if collect.ProxmoxPresent(cfg.RacineSys) {
		px := collect.NewProxmox(cfg.RacineSys)
		px.DisquesRacine = r.DisquesVM
		liste = append(liste, px)
		r.Proxmox = true
	}
	r.IgnorerCertificats(cfg.CertificatsIgnorer)
	liste = append(liste, r)
	// libvirt/KVM, Incus/LXD, LXC, nspawn (SPEC § 214.10) : invités en marche
	// lus dans les cgroups, liste complète par l'assistant root. Placé après
	// Racine : il lit son fichier du même passage.
	if collect.Conteneur() == "" && collect.HyperviseursPresents("/", cfg.RacineSys) {
		hv := collect.NewHyperviseurs(cfg.RacineSys)
		hv.Racine = r.InvitesHV
		r.Hyperviseurs = hv.VuInvites
		liste = append(liste, hv)
	}
	if cfg.Systemd {
		s := collect.NewSystemd(cfg.SystemdIgnorer)
		if cfg.SystemdValidation {
			s.Valider(cfg.SystemdSurveiller)
		}
		liste = append(liste, s)
	}
	// Heure encore reçue d'Internet ou du réseau ? (SPEC § 410). Pas dans un
	// conteneur : l'horloge est celle de l'hôte, qui a sa propre alerte.
	if collect.Conteneur() == "" {
		liste = append(liste, collect.NewHeure())
	}
	if cfg.MisesAJour {
		liste = append(liste, collect.NewMisesAJour())
	}
	// Checks des modèles de surveillance (SPEC.md § 24.10), sauf refus local.
	// « contient » : refus local (MIRADOR_CHECKS_CONTIENT=non) et un
	// changement par heure au plus (revue du 28/11, M4).
	if cfg.ChecksActifs && len(cfg.Checks) > 0 {
		o := checks.Options{SansContient: !cfg.ChecksContient, Journal: journal, Docker: cfg.Docker}
		if cfg.Serveur != "" {
			o.FichierContient = checks.FichierContient(cfg.FichierConfigDistante)
		}
		liste = append(liste, checks.NouveauAvec(cfg.Checks, cfg.RacineProc, o))
	}
	// Trafic web (SPEC § 219) : seulement si le serveur l'a demandé (module
	// actif, machine non exclue) ; lu en continu, compté par minute.
	if cfg.TraficWeb {
		o := webtrafic.Options{Ignorer: cfg.TraficWebIgnorer, Docker: cfg.Docker, Journal: journal,
			SansDetail: cfg.TraficWebSansDetail, Adresses: cfg.TraficWebAdresses, Formats: cfg.TraficWebFormats}
		for _, r := range cfg.TraficWebRepli {
			o.Repli = append(o.Repli, webtrafic.Repli{Serveur: r.Serveur, Adresse: r.Adresse})
		}
		// Chemins du direct masqués comme les logs (jetons dans une adresse).
		if m, err := logs.NewMasqueur(cfg.Masquage, cfg.MasquagePerso); err == nil {
			o.Masquer = m.Masquer
		}
		liste = append(liste, webtrafic.Nouveau(o))
	}
	if cfg.Docker != "" && cfg.DockerMetriques {
		if d, err := collect.NewDocker(cfg.Docker); err == nil {
			// Sortie du test de santé masquée comme les logs (SPEC § 123).
			if m, err := logs.NewMasqueur(cfg.Masquage, cfg.MasquagePerso); err == nil {
				d.Masquer = m.Masquer
			}
			// Bases de données lues par leur exporteur (SPEC § 423).
			d.Bases = collect.NouvellesBasesDocker(journal)
			r.NomConteneur = d.NomConteneur
			liste = append(liste, d, d.Bases)
		} else {
			journal.Error("collecteur Docker désactivé", "erreur", err)
		}
	}
	return liste
}

// ecoutes : adresses et ports ouverts ; avec l'IPAM (SPEC § 158), préfixe
// et MAC des adresses en plus.
func ecoutes(cfg config.Agent) *collect.Ecoutes {
	e := collect.NewEcoutes(cfg.RacineProc)
	e.IPAM, e.Sys = cfg.Ipam, cfg.RacineSys
	return e
}
