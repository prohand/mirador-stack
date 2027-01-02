// SPDX-License-Identifier: GPL-3.0-or-later

package diagnostic

import (
	"errors"
	"strings"
	"testing"
)

// Le conseil donne le port de l'adresse du serveur, pas toujours 443 (SPEC § 615).
func TestConseilProxyPort(t *testing.T) {
	if e := erreurParProxy(errors.New("Forbidden"), "mirador.example.org", "8443"); !strings.Contains(e.Conseil, "mirador.example.org:8443 ") {
		t.Error(e.Conseil)
	}
}
