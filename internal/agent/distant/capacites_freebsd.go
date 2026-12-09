// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import "mirador-stack/internal/protocole"

// Agent FreeBSD : mêmes capacités réduites que l'agent Windows (SPEC § 175) :
// ni Proxmox, ni IPAM, ni mise à jour automatique.
func init() { Capacites = protocole.CapacitesFreeBSD }
