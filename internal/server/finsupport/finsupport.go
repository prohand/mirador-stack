// SPDX-License-Identifier: GPL-3.0-or-later

// Package finsupport donne la fin de support d'un système d'après ce que
// l'agent en dit déjà (SPEC § 280). Table fixe, sans réseau.
package finsupport

import (
	"strings"
	"time"
)

// Linux : fin de support d'après les étiquettes de node_os_info. proxmox :
// la machine est un serveur Proxmox VE ou Backup Server (c'est alors la
// version de Proxmox qui compte, pas celle de Debian). Zéro : pas de date
// connue (version récente, distribution en continu, système inconnu).
func Linux(id, version, nom string, estProxmox bool) time.Time {
	majeure, reste, _ := strings.Cut(version, ".")
	switch id {
	case "debian":
		if estProxmox {
			return date(proxmox[majeure])
		}
	case "raspbian":
		id = "debian"
	case "centos":
		if strings.Contains(nom, "Stream") {
			return date(centosStream[majeure])
		}
		return date(centos[majeure])
	}
	t := linux[id]
	// Du plus précis au plus général : « 3.21.3 », « 3.21 », « 3 »
	// (Alpine suit 3.21, Debian 12.5 suit 12).
	mineure, _, _ := strings.Cut(reste, ".")
	for _, v := range []string{version, majeure + "." + mineure, majeure} {
		if d := t[v]; d != "" {
			return date(d)
		}
	}
	return time.Time{}
}

// Windows : fin de support d'après node_uname_info : release « 10.0.26100 »
// et texte « Windows 11 Pro 24H2 (26100.2033) ». Les éditions LTSC et IoT
// ont d'autres dates : pas de date plutôt qu'une fausse.
func Windows(release, texte string) time.Time {
	build := release[strings.LastIndexByte(release, '.')+1:]
	if strings.Contains(texte, "LTS") || strings.Contains(texte, "IoT") {
		return time.Time{}
	}
	if strings.Contains(texte, "Server") {
		return date(windowsServeur[build])
	}
	d := windowsPoste[build]
	if strings.Contains(texte, "Enterprise") || strings.Contains(texte, "Education") {
		return date(d[1])
	}
	return date(d[0])
}

// Base : fin de support d'une base de données (« PostgreSQL », « MySQL »,
// « MariaDB », « Redis », « Valkey », « MongoDB »), d'après sa version (« 16.4 », « 10.11.14 »).
func Base(moteur, version string) time.Time {
	majeure, reste, _ := strings.Cut(version, ".")
	mineure, _, _ := strings.Cut(reste, ".")
	if d := bases[moteur][majeure+"."+mineure]; d != "" {
		return date(d)
	}
	if moteur == "PostgreSQL" {
		return date(bases[moteur][majeure])
	}
	return time.Time{}
}

func date(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}
