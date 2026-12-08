// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"

	"mirador-stack/internal/i18n"
)

// TestPreTraduire : {{t "…"}} remplacé à la lecture seulement là où le
// rendu est le même qu'avec la fonction t (SPEC § 159).
func TestPreTraduire(t *testing.T) {
	cas := []struct{ entree, attendu string }{
		// Texte de la page : remplacé, apostrophe gardée, < et & échappés.
		{`<p>{{t "Vue d'ensemble"}}</p>`, `<p>Vue d'ensemble</p>`},
		{`<p>{{t "a < b & c"}}</p>`, `<p>a &lt; b &amp; c</p>`},
		// Attribut sans caractère spécial : remplacé.
		{`<a title="{{t "Supprimer"}}">`, `<a title="Supprimer">`},
		// Attribut avec apostrophe : laissé à t (qui l'échappe).
		{`<a title="{{t "Vue d'ensemble"}}">`, `<a title="{{t "Vue d'ensemble"}}">`},
		// Adresse : laissée à t.
		{`<a href="/x?q={{t "Supprimer"}}">`, `<a href="/x?q={{t "Supprimer"}}">`},
		// Avec une valeur ou un tiret : laissé.
		{`{{t .Titre}} {{- t "a"}}`, `{{t .Titre}} {{- t "a"}}`},
	}
	for _, c := range cas {
		if v := preTraduire(i18n.FR, c.entree); v != c.attendu {
			t.Errorf("%s → %s, attendu %s", c.entree, v, c.attendu)
		}
	}
	if v := preTraduire(i18n.EN, `<h2>{{t "Enregistrer"}}</h2>`); v != `<h2>Save</h2>` {
		t.Errorf("anglais : %s", v)
	}
}
