// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package collect

import "time"

// horlogeMono : sert aux timers systemd, donc à Linux seulement.
func horlogeMono() time.Duration { return 0 }
