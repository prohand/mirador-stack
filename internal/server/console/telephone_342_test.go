// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
)

// Haut des pages sur téléphone (SPEC § 342) : bouton court à côté du titre.
func TestTelephone342(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	for _, page := range []string{"/", "/machines", "/applications", "/backups", "/tasks", "/probes"} {
		_, corps, _ := b.get(cl, page)
		if !strings.Contains(corps, `titre-page titre-court"`) || !strings.Contains(corps, `<span class="seul-tel">+ Ajouter</span>`) {
			t.Errorf("%s : bouton court absent", page)
		}
	}
}
