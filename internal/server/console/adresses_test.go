// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Adresse d'une sonde avec un secret (SPEC § 304) : aucune page ouverte au
// rôle lecture ne le montre ; l'adresse, elle, reste lisible.
func TestAdressesSansSecretLecture(t *testing.T) {
	b := nouveauBanc(t)
	admin, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	for _, cible := range []string{"https://u:SECRET@cloud.example/etat?token=SECRET", "https://u:SEC/SECRET@cloud.example/etat"} {
		if err := flotte.EnregistrerSondes(ctx, b.c.db, []essais.Sonde{{Nom: "Site", Type: essais.HTTP, Cible: cible, Depuis: essais.ServeurLocal}}, "test", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.c.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le, resume) VALUES
		(7, 'SondeEnEchec', '{"alertname":"SondeEnEchec","severity":"critical","sonde":"Site","cible":"https://u:SECRET@cloud.example/etat?token=SECRET"}', 'critical', 'active', 1, 1, 'Sonde Site en échec (https://cloud.example/etat…)')`); err != nil {
		t.Fatal(err)
	}
	lea := b.connecterLecture(t)
	for _, chemin := range []string{"/alerts/7", "/audit?periode=tout", "/audit.csv?periode=tout", "/probes", "/probes/Site"} {
		code, corps, _ := b.get(lea, chemin)
		if code != http.StatusOK || !strings.Contains(corps, "cloud.example/etat") {
			t.Errorf("%s : %d, adresse absente", chemin, code)
		}
		if strings.Contains(corps, "SECRET") {
			t.Errorf("%s : secret montré", chemin)
		}
	}
	// L'administrateur retrouve l'adresse entière là où elle se règle.
	if _, corps, _ := b.get(admin, "/probes/Site"); !strings.Contains(corps, "SECRET") {
		t.Error("page de la sonde (administrateur) : adresse coupée")
	}
}
