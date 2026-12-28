// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Dossiers de l'agent sous Windows (SPEC § 168) : tout sous
// %ProgramData%\mirador-agent, dont les droits sont posés par l'installateur
// (Administrateurs et SYSTEM en écriture, le compte du service en lecture
// sur la configuration, en écriture sur « donnees »).
var (
	DossierConfig    = filepath.Join(programData(), "mirador-agent")
	DossierEtat      = filepath.Join(DossierConfig, "donnees")
	DossierExecution = DossierEtat
)

// programData : %ProgramData%, ou C:\ProgramData s'il est vide ou relatif
// (variable modifiable : on ne suit qu'un chemin absolu).
func programData() string {
	if d := os.Getenv("ProgramData"); filepath.IsAbs(d) {
		return d
	}
	return `C:\ProgramData`
}

// adapterSysteme coupe ce qui n'existe pas sous Windows : systemd, paquets
// apt, capteurs, Docker, assistant root et ses résultats, certificats en
// fichiers. Le journal reste actif : il lit les journaux d'événements.
func adapterSysteme(a *Agent) {
	a.RacineProc, a.RacineSys = "", ""
	a.Systemd, a.MisesAJour, a.Temperatures = false, false, false
	a.DockerMetriques, a.LogsDocker = false, false
	a.EnvoyerPareFeu, a.EnvoyerSmart, a.EnvoyerCertificats = false, false, false
	a.Certificats, a.CertificatsDistants, a.FichiersDistants = nil, false, false
	a.MajRacine = false
	// Token : écrit par l'agent lui-même à l'enrôlement, donc dans le dossier
	// où le compte du service peut écrire (lisible par lui et les
	// administrateurs seulement).
	a.FichierToken = filepath.Join(DossierEtat, "token")
	// Motifs de bruit de journald sans objet ici.
	a.LogsBruit = ""
}

// identifiantSysteme : MachineGuid, identifiant créé à l'installation de
// Windows (différent sur chaque machine, sauf clone non « sysprep »).
func identifiantSysteme() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue("MachineGuid")
	if err != nil {
		return ""
	}
	return v
}

// conseilDroits : correction proposée pour un token lisible par tous.
const conseilDroits = "retirer la lecture à Tout le monde, Utilisateurs et Utilisateurs authentifiés (relancer mirador-agent-install.ps1 remet les bons droits)"

// lisibleParTous : un des groupes « tout le monde » (Tout le monde,
// Utilisateurs authentifiés, Utilisateurs) peut-il lire le fichier ?
// Sous Windows, les droits Unix rendus par Go sont fictifs (toujours 0666) :
// on lit la liste des droits (DACL) du fichier.
func lisibleParTous(chemin string, _ os.FileInfo) bool {
	sd, err := windows.GetNamedSecurityInfo(chemin, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false // illisible pour nous : la lecture du fichier dira la suite
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return false
	}
	if dacl == nil {
		return true // DACL nulle : accès total pour tous
	}
	var larges []*windows.SID
	for _, t := range []windows.WELL_KNOWN_SID_TYPE{windows.WinWorldSid, windows.WinAuthenticatedUserSid, windows.WinBuiltinUsersSid} {
		if sid, err := windows.CreateWellKnownSid(t); err == nil {
			larges = append(larges, sid)
		}
	}
	const lecture = 0x1 | 0x80000000 | 0x10000000 // FILE_READ_DATA, GENERIC_READ, GENERIC_ALL
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(dacl, i, &ace) != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask&lecture == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)) // #nosec G103 -- SID rangé dans l'ACE
		for _, l := range larges {
			if sid.Equals(l) {
				return true
			}
		}
	}
	return false
}
