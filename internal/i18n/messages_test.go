// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import (
	"strings"
	"testing"
	"time"
)

// Texte très long (SPEC § 305) : rendu tel quel, tout de suite.
func TestMessageTresLong(t *testing.T) {
	s := "z : incident " + strings.Repeat("0", 1<<20) + " : x"
	t0 := time.Now()
	if got := Message(EN, s); got != s {
		t.Error("texte changé")
	}
	if d := time.Since(t0); d > time.Second {
		t.Errorf("%s", d)
	}
}
