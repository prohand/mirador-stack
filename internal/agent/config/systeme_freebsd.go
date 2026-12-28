// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Dossiers de l'agent sous FreeBSD (SPEC § 175), selon les usages du
// système : logiciels ajoutés sous /usr/local, état sous /var/db.
const (
	DossierConfig    = "/usr/local/etc/mirador-agent" // configuration, clés
	DossierEtat      = "/var/db/mirador-agent"        // état : token, jeton, tampon, binaires
	DossierExecution = "/var/run/mirador-agent"
)

// Exclusions par défaut propres à FreeBSD : systèmes de fichiers virtuels
// et interfaces internes (boucle, pf, IPsec).
const (
	typesFSFreeBSD    = `^(autofs|devfs|fdescfs|linprocfs|linsysfs|mqueuefs|nullfs|procfs|tmpfs)$`
	interfacesFreeBSD = `^(lo|pflog|pfsync|enc|epair|bridge|tap|tun|vm-)`
)

// adapterSysteme coupe ce qui n'existe pas sous FreeBSD : systemd, apt,
// /proc et /sys, Docker, assistant root et ses résultats. Les logs (fichier
// /var/log/messages) restent actifs.
func adapterSysteme(a *Agent) {
	a.RacineProc, a.RacineSys = "", ""
	a.Systemd, a.MisesAJour, a.Temperatures = false, false, false
	a.DockerMetriques, a.LogsDocker = false, false
	a.EnvoyerPareFeu, a.EnvoyerSmart, a.EnvoyerCertificats = false, false, false
	a.Certificats, a.CertificatsDistants, a.FichiersDistants = nil, false, false
	a.MajRacine = false
	// Token : écrit par l'agent lui-même à l'enrôlement, donc dans son
	// dossier d'état (la configuration appartient à root).
	a.FichierToken = filepath.Join(DossierEtat, "token")
	a.ExclureTypesFS = typesFSFreeBSD
	a.ExclureInterfaces = interfacesFreeBSD
	a.ExclureMontages = `^/(dev|proc)($|/)`
	// Motifs de bruit de journald sans objet ici.
	a.LogsBruit = ""
}

// identifiantSysteme : kern.hostuuid, identifiant de la machine posé au
// premier démarrage (/etc/hostid).
func identifiantSysteme() string {
	v, err := unix.Sysctl("kern.hostuuid")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// conseilDroits : correction proposée pour un token lisible par tous.
const conseilDroits = "chmod 0640 ou 0600"

// lisibleParTous : droit de lecture pour « les autres ».
func lisibleParTous(_ string, info os.FileInfo) bool { return info.Mode().Perm()&0o004 != 0 }
