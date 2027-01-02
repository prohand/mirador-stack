// SPDX-License-Identifier: GPL-3.0-or-later

// Package scriptblocage embarque le script mirador-blocage (liste de blocage
// dans nftables) à deux endroits : dans mirador-server, qui le donne à
// l'installation, et dans mirador-agent, dont l'assistant root pose les
// nouvelles versions (SPEC § 616). Dans l'agent, il est couvert par la
// signature du binaire.
package scriptblocage

import _ "embed" // script embarqué

// Script : mirador-blocage.sh, tel que dans le dépôt.
//
//go:embed mirador-blocage.sh
var Script []byte
