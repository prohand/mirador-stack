// SPDX-License-Identifier: GPL-3.0-or-later

package certsyslog

import (
	"net"

	"mirador-stack/internal/adresses"
)

// Les tests joignent leurs serveurs simulés sur 127.0.0.1.
func init() { adresses.RefusLocal = func(net.IP) bool { return false } }
