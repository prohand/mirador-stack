// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"math"
	"testing"
)

// Erreurs 5xx envoyées par l'agent (SPEC § 219.17) : bornes et nettoyage.
func TestValiderTraficWebErreurs(t *testing.T) {
	bonne := func() DirectLigne {
		return DirectLigne{T: 1, Site: "a\nb", Methode: "GET", Chemin: "/x", Code: 502, Duree: -1, Octets: -1, Client: "198.51.100.7"}
	}
	e := TraficWebErreurs{Lignes: []DirectLigne{bonne()}, Perdues: 3}
	if err := e.Valider(); err != nil || e.Lignes[0].Site == "a\nb" {
		t.Fatalf("bonne : %v, %q", err, e.Lignes[0].Site)
	}
	for nom, change := range map[string]func(*TraficWebErreurs){
		"code 404":       func(e *TraficWebErreurs) { e.Lignes[0].Code = 404 },
		"heure nulle":    func(e *TraficWebErreurs) { e.Lignes[0].T = 0 },
		"durée NaN":      func(e *TraficWebErreurs) { e.Lignes[0].Duree = math.NaN() },
		"octets":         func(e *TraficWebErreurs) { e.Lignes[0].Octets = -5 },
		"perdues":        func(e *TraficWebErreurs) { e.Perdues = -1 },
		"trop de lignes": func(e *TraficWebErreurs) { e.Lignes = make([]DirectLigne, ErreursWebLignes+1) },
	} {
		e := TraficWebErreurs{Lignes: []DirectLigne{bonne()}}
		change(&e)
		if e.Valider() == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
}
