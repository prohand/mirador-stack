// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// Nom du conteneur : attendu quelques passages, puis l'identifiant sert de
// nom ; jamais deux séries identiques.
func TestAjouterBases(t *testing.T) {
	noms := map[string]string{}
	r := &Racine{NomConteneur: func(id string) string { return noms[id] }}
	bases := []racine.BaseFichier{
		{Chemin: "/data/a.db", Conteneur: "0123456789ab", Moteur: "sqlite", Octets: 10, Ecriture: time.Unix(1000, 0), Ouverte: true},
		{Chemin: "/data/a.db", Conteneur: "ffffffffffff", Moteur: "sqlite", Octets: 20, Ecriture: time.Unix(1000, 0)},
	}
	passage := func() (conteneurs []string) {
		b := metrics.NewBatch(20, nil)
		b.Reset(1)
		r.ajouterBases(b, bases)
		for _, s := range b.Samples {
			if s.Name == "mirador_base_fichier_octets" {
				conteneurs = append(conteneurs, s.Labels[1].Value)
			}
		}
		return conteneurs
	}
	if l := passage(); len(l) != 0 {
		t.Errorf("avant Docker : %q", l)
	}
	noms["0123456789ab"] = "maison"
	if l := passage(); len(l) != 1 || l[0] != "maison" {
		t.Errorf("Docker relevé : %q", l)
	}
	if l := passage(); len(l) != 2 || l[1] != "ffffffffffff" {
		t.Errorf("nom inconnu : %q", l)
	}
	noms["ffffffffffff"] = "maison"
	if l := passage(); len(l) != 1 {
		t.Errorf("même nom : %q", l)
	}
}
