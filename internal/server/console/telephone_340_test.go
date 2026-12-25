// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"

	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Fiche d'une sonde (SPEC § 340) : formulaire replié et en bas de page,
// machine et origine écrites une seule fois.
func TestFicheSondeCourte(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas")
	if err := flotte.EnregistrerSondes(t.Context(), b.c.db, []essais.Sonde{{Nom: "Web", Type: essais.HTTP, Cible: "https://web.exemple/", Depuis: "serveur", Machine: "nas"}}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/probes/Web")
	for _, attendu := range []string{`fiche-tete fiche-sonde"`, `<span class="seul-tel">↻ Vérifier</span>`, `<span class="seul-tel">Sonde HTTP · </span><code>https://web.exemple/</code>`, `<details class="carte" id="modifier">`, `<details class="changer-etiquettes">`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("%q absent", attendu)
		}
	}
	for _, retire := range []string{"<small>sonde la machine</small>", "<small>faite depuis</small>", "<h2>Liens</h2>"} {
		if strings.Contains(corps, retire) {
			t.Errorf("%q déjà dit en haut de la fiche", retire)
		}
	}
	if i, j := strings.Index(corps, "Derniers événements"), strings.Index(corps, `id="modifier"`); i < 0 || j < i {
		t.Error("formulaire attendu après les événements")
	}
}
