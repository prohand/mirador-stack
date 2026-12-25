// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/modeles"
)

// Revue du 25/12, n° 27 : la page des seuils dit ce que le système de la
// machine (Windows, FreeBSD) ne permet pas de tester.
func TestChecksImpossiblesAffiches(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for nom, capacites := range map[string]string{"srv-win": protocole.CapacitesWindows, "srv-linux": protocole.Capacites, "jamais-vu": ""} {
		if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le, capacites) VALUES (?, 'approuvee', 'agent', 1, 1, ?)`, nom, capacites); err != nil {
			t.Fatal(err)
		}
		id, err := flotte.IDMachine(context.Background(), b.c.db, nom)
		if err != nil {
			t.Fatal(err)
		}
		if err := modeles.Definir(context.Background(), b.c.db, fmt.Sprintf("machine:%d", id), "sauvegarde", modeles.EtatActif, nil,
			map[string][]string{"dossiers": {"/srv/sauvegardes"}}, "admin", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	page := func(nom string) string {
		t.Helper()
		code, corps, _ := b.get(c, "/machines/"+nom+"/templates/sauvegarde")
		if code != 200 {
			t.Fatalf("%s : code %d", nom, code)
		}
		return corps
	}
	if p := page("srv-win"); !strings.Contains(p, "Pas possible sur le système de cette machine : Fichiers de sauvegarde, Dossiers de sauvegarde.") {
		t.Error("Windows : checks impossibles non signalés")
	}
	for _, nom := range []string{"srv-linux", "jamais-vu"} {
		if strings.Contains(page(nom), "Pas possible sur le système") {
			t.Errorf("%s : signalé à tort", nom)
		}
	}
}
