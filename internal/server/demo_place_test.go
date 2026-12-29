// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// placeDemo : ce qui remplit les disques (SPEC § 519), valeurs inventées ; jour :
// il y a tant de jours.
func placeDemo(mk func(nom string, v func(jour int) float64, etq ...string)) {
	const gio = 1 << 30
	fixe := func(x float64) func(int) float64 { return func(int) float64 { return x } }
	mk("mirador_place_lecture_timestamp_seconds", fixe(float64(time.Now().Add(-7*time.Hour).Unix())))
	mk("mirador_place_occupe_octets", fixe(55*gio), "montage", "/")
	mk("mirador_place_sans_nom_octets", fixe(6*gio), "montage", "/")
	mk("mirador_place_occupe_octets", fixe(9*gio), "montage", "/srv/donnees")
	mk("mirador_place_arret", fixe(1), "montage", "/srv/donnees", "raison", "lent")
	for _, x := range []struct {
		montage, chemin, genre, conteneur string
		taille, parJour                   float64
	}{
		{"/", "/var/lib/docker", "dossier", "", 23, 0.4}, {"/", "/var/lib/docker/overlay2", "dossier", "", 17, 0},
		{"/", "/var/lib/docker/containers/4f1c2ab09d7e", "dossier", "traefik", 4.2, 0.4},
		{"/", "/opt/pangolin/config/traefik/logs", "dossier", "", 14, 1.8},
		{"/", "/opt/pangolin/config/traefik/logs/access.log", "fichier", "", 9.6, 1.3},
		{"/", "/var/log/journal", "dossier", "", 3.9, 0}, {"/", "/usr", "dossier", "", 3.1, 0},
		{"/srv/donnees", "/srv/donnees/photos", "dossier", "", 6.4, 0.2},
	} {
		mk("mirador_place_octets", func(jour int) float64 { return (x.taille - x.parJour*float64(jour)) * gio },
			"montage", x.montage, "chemin", x.chemin, "genre", x.genre, "conteneur", x.conteneur)
	}
}

// historiquePlaceDemo : la veille, toutes les cinq minutes autour de l'heure
// actuelle. Rien sept jours avant : la démo n'a pas de moyennes gardées.
func historiquePlaceDemo(t *testing.T, s *Serveur, now time.Time) {
	t.Helper()
	var l []stockage.Serie
	placeDemo(func(nom string, v func(jour int) float64, etq ...string) {
		x := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: "srv-test"},
			{Nom: "job", Valeur: "integrations/unix"}, {Nom: "site", Valeur: "maison"}, {Nom: "env", Valeur: "vm"}}}
		for j := 0; j+1 < len(etq); j += 2 {
			x.Remplacer(etq[j], etq[j+1])
		}
		for m := -60; m <= 120; m += 5 {
			x.Points = append(x.Points, stockage.Point{T: now.Add(time.Duration(m-1440) * time.Minute).UnixMilli(), V: v(1)})
		}
		l = append(l, x)
	})
	if err := s.met.Ecrire(t.Context(), l); err != nil {
		t.Fatal(err)
	}
}
