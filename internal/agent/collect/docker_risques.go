// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"path"
	"slices"
	"strconv"
	"strings"
)

// Droits risqués d'un conteneur (SPEC § 351), lus dans les réponses déjà
// demandées à Docker : aucune requête de plus. Quatre séries au plus par
// conteneur en marche :
//
//	node_docker_container_risk{name, project, risk, detail} = 1
//	  risk = privilegie | socket | hote | capacites | port
//
//   - socket : le socket de Docker est monté dans le conteneur. « Lecture
//     seule » ne change rien : l'API accepte quand même les ordres.
//   - hote : dossier sensible de la machine monté en écriture.
//   - port : ports publiés sur toutes les adresses. Docker les ouvre dans
//     iptables sans passer par ufw ou firewalld.

// capacitesFortes : l'une d'elles suffit pour sortir du conteneur.
var capacitesFortes = []string{"ALL", "SYS_ADMIN", "SYS_MODULE", "SYS_PTRACE", "SYS_RAWIO", "DAC_READ_SEARCH"}

// dossiersSensibles : montés en écriture, ils donnent la machine.
var dossiersSensibles = []string{"/", "/boot", "/etc", "/root", "/usr", "/var/lib/docker"}

const maxDetailRisque = 200

// risquesConteneur : couples risque, détail.
func risquesConteneur(c conteneurListe, det conteneurDetail) [][2]string {
	var out [][2]string
	ajouter := func(risque string, details []string) {
		slices.Sort(details)
		d := strings.Join(slices.Compact(details), ", ")
		if len(d) > maxDetailRisque { // coupé entre deux éléments
			d = d[:strings.LastIndex(d[:maxDetailRisque], ", ")+1] + " …"
		}
		out = append(out, [2]string{risque, d})
	}
	if det.HostConfig.Privileged {
		ajouter("privilegie", nil)
	}
	var caps, hote, ports []string
	for _, x := range det.HostConfig.CapAdd {
		if x = strings.TrimPrefix(strings.ToUpper(x), "CAP_"); slices.Contains(capacitesFortes, x) {
			caps = append(caps, x)
		}
	}
	socket := false
	for _, m := range det.Mounts {
		src := path.Clean(m.Source)
		switch base := path.Base(src); {
		case base == "docker.sock" || base == "podman.sock" || base == "containerd.sock" || src == "/run" || src == "/var/run":
			socket = true
		case m.RW && slices.Contains(dossiersSensibles, src):
			hote = append(hote, src)
		}
	}
	for _, p := range c.Ports {
		if p.PublicPort > 0 && (p.IP == "0.0.0.0" || p.IP == "::") {
			ports = append(ports, strconv.Itoa(p.PublicPort)+":"+strconv.Itoa(p.PrivatePort)+"/"+p.Type)
		}
	}
	if socket {
		ajouter("socket", nil)
	}
	if len(hote) > 0 {
		ajouter("hote", hote)
	}
	if len(caps) > 0 {
		ajouter("capacites", caps)
	}
	if len(ports) > 0 {
		ajouter("port", ports)
	}
	return out
}
