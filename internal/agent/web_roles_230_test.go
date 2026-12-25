// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"testing"

	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/protocole"
)

// fauxWeb : collecteur du trafic web réduit à ses rôles.
type fauxWeb struct {
	collecteurCompte
	recues  int
	garder  bool
	filtre  *protocole.FiltreDirect
	directs int

	attaques bool
}

func (f *fauxWeb) ReleverDirect(bool) *protocole.DirectWeb {
	f.directs++
	return &protocole.DirectWeb{}
}
func (f *fauxWeb) FiltrerDirect(x *protocole.FiltreDirect) { f.filtre = x }
func (f *fauxWeb) HeuresFinies() []protocole.TraficWebHeure {
	return []protocole.TraficWebHeure{{}}
}
func (f *fauxWeb) HeuresRecues(h []protocole.TraficWebHeure) { f.recues += len(h) }
func (f *fauxWeb) GarderErreurs(oui bool)                    { f.garder = oui }
func (f *fauxWeb) GarderAttaques(oui bool)                   { f.attaques = oui }
func (f *fauxWeb) Attaques() protocole.AttaquesWeb {
	return protocole.AttaquesWeb{Lignes: []protocole.AttaqueWeb{{}}}
}
func (f *fauxWeb) Erreurs5xx() protocole.TraficWebErreurs { return protocole.TraficWebErreurs{} }

// Revue du 16/12 (SPEC § 230.4) : les rôles du trafic web, trouvés une
// fois à la création, mènent au bon collecteur ; sans lui, rien.
func TestRolesWeb(t *testing.T) {
	cfg := cfgTest("http://127.0.0.1:1/")
	web := &fauxWeb{collecteurCompte: collecteurCompte{nom: "web"}}
	a := NouveauAvec(cfg, "x", journalMuet(), Options{Collecteurs: []collect.Collecteur{&collecteurCompte{nom: "cpu"}, web}, Job: "node"})
	f := &protocole.FiltreDirect{}
	a.FiltreWeb(f)
	a.GarderErreursWeb(true)
	a.GarderAttaquesWeb(true)
	if !web.attaques || len(a.AttaquesWeb().Lignes) != 1 {
		t.Error("attaques web")
	}
	if a.ReleveWeb(true) == nil || web.directs != 1 || web.filtre != f || !web.garder {
		t.Fatalf("direct %d, filtre %v, garder %v", web.directs, web.filtre, web.garder)
	}
	a.HeuresWebRecues(a.HeuresWeb())
	if web.recues != 1 {
		t.Fatalf("%d heures reçues", web.recues)
	}

	sans := NouveauAvec(cfg, "x", journalMuet(), Options{Collecteurs: []collect.Collecteur{&collecteurCompte{nom: "cpu"}}, Job: "node"})
	sans.FiltreWeb(f)
	sans.GarderErreursWeb(true)
	sans.HeuresWebRecues(nil)
	if sans.ReleveWeb(true) != nil || sans.HeuresWeb() != nil {
		t.Fatal("rôles web sans collecteur web")
	}
}
