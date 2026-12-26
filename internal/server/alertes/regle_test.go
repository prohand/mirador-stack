// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"strings"
	"testing"
)

// Tâche PBS (SPEC § 421) : nom lisible dans le texte, étiquette intacte.
func TestTexteTachePBS(t *testing.T) {
	const txt = "Tâche {{ $labels.tache }} en échec"
	g, err := compilerModele(txt)
	if err != nil {
		t.Fatal(err)
	}
	e := map[string]string{"source": "pbs", "tache": `syncjob \x2d:local:next\x2doffsite::s\x2d1a2b`}
	if x := remplir(g, txt, e, 1); x != "Tâche syncjob local → next-offsite en échec" {
		t.Error(x)
	}
	if !strings.HasPrefix(e["tache"], `syncjob \x2d`) {
		t.Error("étiquette changée :", e["tache"])
	}
	e["source"] = "systemd"
	if x := remplir(g, txt, e, 1); !strings.Contains(x, `\x2d`) {
		t.Error("autre source :", x)
	}
}
