// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !freebsd

package config

import "os"

// Dossiers de l'agent sous Linux.
const (
	DossierConfig    = "/etc/mirador-agent"     // configuration, token, clés
	DossierEtat      = "/var/lib/mirador-agent" // état : jeton, curseur, tampon, binaires
	DossierExecution = "/run/mirador-agent"     // fichiers de l'assistant root
)

// adapterSysteme : rien à changer sous Linux.
func adapterSysteme(*Agent) {}

// identifiantSysteme : rien sous Linux (/etc/machine-id est lu directement).
func identifiantSysteme() string { return "" }

// conseilDroits : correction proposée pour un token lisible par tous.
const conseilDroits = "chmod 0640 ou 0600"

// lisibleParTous : droit de lecture pour « les autres ».
func lisibleParTous(_ string, info os.FileInfo) bool { return info.Mode().Perm()&0o004 != 0 }
