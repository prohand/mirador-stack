// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// Une adresse est cherchée entière, sans relire tous les blocs (SPEC § 544).
func TestAdresses(t *testing.T) {
	for _, x := range []struct {
		texte string
		ips   []string
	}{
		{"Failed password from 203.0.113.7 port 22", []string{"203.0.113.7"}},
		{"rhost=203.0.113.7, puis 198.51.100.9.", []string{"203.0.113.7", "198.51.100.9"}},
		{"[203.0.113.7]:443", []string{"203.0.113.7"}},
		{"203.0.113.7", []string{"203.0.113.7"}},
		{"version 1.2.3, 1.203.0.113.7 et 203.0.113.7.5", nil},
		{"203.0.113.", nil},
		{"", nil},
	} {
		var l []string
		adresses(x.texte, func(s string) { l = append(l, s) })
		if !slices.Equal(l, x.ips) {
			t.Errorf("%q : %q", x.texte, l)
		}
		// Même règle pour garder une ligne : sinon l'index en cacherait.
		if g := contientAdresse(x.texte, "203.0.113.7"); g != slices.Contains(x.ips, "203.0.113.7") {
			t.Errorf("%q : gardée %v", x.texte, g)
		}
	}
	if contientAdresse("203.0.113.71 203.0.113.7x", "203.0.113.7") != true || contientAdresse("1203.0.113.7", "203.0.113.7") {
		t.Error("adresse entière")
	}
}

func TestChercherAdresse(t *testing.T) {
	h := nouvelleHorloge(t0)
	m, err := Ouvrir(Options{Dossier: t.TempDir(), Maintenant: h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Fermer()
	const blocs = 30
	for i := range blocs {
		h.regler(t0.Add(time.Duration(i) * time.Minute))
		var lot []stockage.Ligne
		for j := range 50 { // les quatre nombres de l'adresse sont dans chaque bloc
			lot = append(lot, stockage.Ligne{T: h.maintenant().UnixMilli(), Champs: map[string]string{"host": "a"}, Msg: fmt.Sprintf("GET 203.113.%d.7 0.203.7.113 %d", j, i)})
		}
		if i == 4 {
			lot = append(lot, stockage.Ligne{T: h.maintenant().UnixMilli(), Champs: map[string]string{"host": "a"}, Msg: "Failed PASSWORD from 203.0.113.7: port 22"},
				stockage.Ligne{T: h.maintenant().UnixMilli(), Champs: map[string]string{"host": "a"}, Msg: "from 203.0.113.71"})
		}
		if err := m.Ecrire(ctx, lot); err != nil {
			t.Fatal(err)
		}
		if err := m.Vider(); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []struct {
		contient       string
		lignes, lusMax int
	}{{"203.0.113.7", 1, 5}, {"203.0.113.71", 1, 5}, {"203.0.113.", 2, blocs}, {"d password FROM 2", 1, 5}, {"ssword from", 1, blocs}, {"203.0.113.9", 0, 5}} {
		r := Requete{Debut: t0.UnixMilli(), Fin: t0.Add(time.Hour).UnixMilli(), Contient: x.contient}
		res, err := m.Chercher(ctx, r, LimitesRechercheDefaut())
		if err != nil || len(res.Lignes) != x.lignes || res.BlocsLus > x.lusMax {
			t.Errorf("%q : %d lignes, %d blocs lus sur %d, %v", x.contient, len(res.Lignes), res.BlocsLus, res.BlocsLus+res.BlocsSautes, err)
		}
		n, err := m.Compter(ctx, r, LimitesRechercheDefaut(), 1, func(string) int { return 0 })
		if err != nil || !n.Complet || n.Tranches[0][0] != x.lignes {
			t.Errorf("%q : compté %v, %v", x.contient, n, err)
		}
	}
}

// Bloc écrit par une version d'avant : ses adresses ne sont pas dans son
// filtre, il est lu quand même.
func TestAdresseBlocAncien(t *testing.T) {
	motsBloc := map[string]struct{}{}
	mots("from 203.0.113.7 port", func(w string) { motsBloc[w] = struct{}{} })
	_, b := nouveauBloom(motsBloc)
	f := nouveauFiltre(Requete{Fin: 10, Contient: "203.0.113.7"})
	if !f.blocPossible(&entete{bloomK: 5, bloom: b}) {
		t.Error("bloc ancien écarté")
	}
	if f.blocPossible(&entete{bloomK: bloomAdresses, bloom: b}) {
		t.Error("bloc neuf sans l'adresse lu")
	}
}
