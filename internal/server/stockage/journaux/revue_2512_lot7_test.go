// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// N° 83 (revue du 25/12) : une recherche arrêtée par la durée ou le nombre
// de blocs se distingue d'une recherche coupée par la limite de lignes.
func TestChercherArretee(t *testing.T) {
	m := ouvrir(t, t.TempDir(), nouvelleHorloge(t0), 1024)
	defer m.Fermer()
	for i := range 200 {
		if err := m.Ecrire(ctx, []stockage.Ligne{ligne(time.Duration(i)*time.Second, "pc", "info", "un message assez long pour remplir vite un bloc de journal")}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	debut, fin := periode(time.Hour)
	chercher := func(limite int, f func(*LimitesRecherche)) Resultat {
		t.Helper()
		lim := LimitesRechercheDefaut()
		f(&lim)
		res, err := m.Chercher(ctx, Requete{Debut: debut, Fin: fin, Limite: limite}, lim)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if r := chercher(1000, func(*LimitesRecherche) {}); r.Tronque || r.Arrete || len(r.Lignes) != 200 {
		t.Errorf("complète : %d lignes, tronquée %v, arrêtée %v", len(r.Lignes), r.Tronque, r.Arrete)
	}
	if r := chercher(5, func(*LimitesRecherche) {}); !r.Tronque || r.Arrete {
		t.Errorf("limite de lignes : tronquée %v, arrêtée %v", r.Tronque, r.Arrete)
	}
	if r := chercher(1000, func(l *LimitesRecherche) { l.Duree = time.Nanosecond }); !r.Tronque || !r.Arrete {
		t.Errorf("durée : tronquée %v, arrêtée %v", r.Tronque, r.Arrete)
	}
	if r := chercher(1000, func(l *LimitesRecherche) { l.MaxBlocs = 1 }); !r.Tronque || !r.Arrete {
		t.Errorf("blocs : tronquée %v, arrêtée %v", r.Tronque, r.Arrete)
	}
}
