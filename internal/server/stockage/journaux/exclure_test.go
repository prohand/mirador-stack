// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"math"
	"testing"

	"mirador-stack/internal/server/stockage"
)

// Mots et textes exclus (SPEC § 341).
func TestExclureTextes(t *testing.T) {
	garde := func(msg string, r Requete) bool {
		r.Fin = math.MaxInt64
		return nouveauFiltre(r).garde(&stockage.Ligne{T: 1, Msg: msg})
	}
	mot := func(w ...string) Requete { return Requete{SansMots: w} }
	texte := func(w ...string) Requete { return Requete{SansTextes: w} }
	for _, c := range []struct {
		msg   string
		r     Requete
		garde bool
	}{
		{"GET /health 200", mot("HEALTH"), false},
		{"GET /healthy 200", mot("health"), true}, // mot entier seulement
		{"depuis 10.0.0.5 port 22", mot("10.0.0.5"), false},
		{"depuis 10.0.0.51 port 22", mot("10.0.0.5"), true},
		{"ligne b", mot("a", "b"), false}, // un seul suffit
		{"GET /healthy 200", texte("/health"), false},
		{"Connexion de alice depuis 10.0.0.5 refusée", texte("connexion de * depuis * refusée"), false},
		{"refusée depuis Connexion de", texte("connexion de * depuis * refusée"), true}, // dans l'ordre
		{"abc", texte("ab*bc"), true},                                                   // les morceaux ne se recouvrent pas
		{"reste", texte("*", " * ", ""), true},                                          // rien d'écrit : rien d'exclu
		{"nginx erreur health", Requete{Mots: "nginx", SansMots: []string{"health"}}, false},
		{"nginx erreur", Requete{Mots: "nginx", Contient: "err", SansMots: []string{"health"}}, true},
	} {
		if g := garde(c.msg, c.r); g != c.garde {
			t.Errorf("%q avec %+v : gardée %v", c.msg, c.r, g)
		}
	}
}

func BenchmarkFiltreExclure(b *testing.B) {
	l := &stockage.Ligne{T: 1, Champs: map[string]string{"host": "nas"}, Msg: "time=2026-12-25T10:00:00Z level=info msg=\"requête servie\" chemin=/api/v1/etat statut=200 duree=12ms client=10.0.0.5"}
	r := Requete{Fin: math.MaxInt64}
	b.Run("sans", func(b *testing.B) {
		f := nouveauFiltre(r)
		for b.Loop() {
			f.garde(l)
		}
	})
	r.SansMots, r.SansTextes = []string{"health", "ping", "debug"}, []string{"connexion de * depuis * refusée", "session opened for user *"}
	b.Run("cinq exclusions", func(b *testing.B) {
		f := nouveauFiltre(r)
		for b.Loop() {
			f.garde(l)
		}
	})
}
