// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"time"

	"golang.org/x/sys/unix"
)

// horlogeMono : temps écoulé depuis le démarrage, sans la mise en veille
// (CLOCK_MONOTONIC, l'horloge des délais de systemd). 0 : illisible.
func horlogeMono() time.Duration {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) != nil {
		return 0
	}
	return time.Duration(ts.Nano())
}
