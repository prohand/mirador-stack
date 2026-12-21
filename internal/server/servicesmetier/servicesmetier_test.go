// SPDX-License-Identifier: GPL-3.0-or-later

package servicesmetier

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	essais "mirador-stack/internal/sondes"
)

type faux map[string][]alertes.Echantillon

func (f faux) Instant(_ context.Context, expr string, _ time.Time) ([]alertes.Echantillon, error) {
	return f[expr], nil
}

func e(v float64, kv ...string) alertes.Echantillon {
	return alertes.Echantillon{Etiquettes: labels.FromStrings(kv...), Valeur: v}
}

func TestLignes(t *testing.T) {
	cs, err := LireLignes("clé sonde Home Assistant\n  conteneur docker01/mosquitto \n\nmachine pi-zigbee\n")
	if err != nil || len(cs) != 3 || !cs[0].Cle || cs[0].Nom != "Home Assistant" || cs[1].Nom != "docker01/mosquitto" || cs[2].Cle {
		t.Fatalf("%+v %v", cs, err)
	}
	if Lignes(Service{Composants: cs}) != "clé sonde Home Assistant\nconteneur docker01/mosquitto\nmachine pi-zigbee\n" {
		t.Error("aller-retour")
	}
	if err := Valider([]Service{{Nom: "Domotique", Composants: cs}}); err != nil {
		t.Error(err)
	}
	for _, mauvais := range [][]Service{
		{{Nom: "", Composants: cs}},
		{{Nom: "A", Composants: nil}},
		{{Nom: "A", Composants: []Composant{{Sorte: "conteneur", Nom: "sans-machine"}}}},
		{{Nom: "A", Composants: []Composant{{Sorte: "routeur", Nom: "x"}}}},
		{{Nom: "A", Composants: cs}, {Nom: "A", Composants: cs}},
	} {
		if Valider(mauvais) == nil {
			t.Errorf("accepté : %+v", mauvais)
		}
	}
}

func TestCalculer(t *testing.T) {
	l := faux{
		`max by (instance, name) (node_docker_container_running)`: {e(1, "instance", "docker01", "name", "ha"), e(1, "instance", "docker01", "name", "z2m"), e(0, "instance", "docker01", "name", "vieux")},
		`max by (instance, name) (node_docker_container_healthy)`: {e(1, "instance", "docker01", "name", "ha"), e(0, "instance", "docker01", "name", "z2m")},
		`max by (sonde, instance, type, cible) (mirador_sonde_succes) or max by (sonde, instance, type, cible) (last_over_time(mirador_sonde_succes[65m]))`:                 {e(1, "sonde", "HA"), e(0, "sonde", "Nextcloud")},
		`max by (sonde, instance, type, cible) (mirador_sonde_duree_secondes) or max by (sonde, instance, type, cible) (last_over_time(mirador_sonde_duree_secondes[65m]))`: {e(0.041, "sonde", "HA")},
		`max by (sonde, instance, type, cible) (mirador_sonde_lente) or max by (sonde, instance, type, cible) (last_over_time(mirador_sonde_lente[65m]))`:                   {e(0, "sonde", "HA")},
	}
	muet := alertes.Alerte{Regle: "AgentMuet", Etat: alertes.Active, Gravite: alertes.Critique, Etiquettes: labels.FromStrings("instance", "nas")}
	disque := alertes.Alerte{Regle: "DisquePlein", Etat: alertes.Active, Gravite: alertes.Avertissement, Etiquettes: labels.FromStrings("instance", "pve1")}
	services := []Service{
		{Nom: "Domotique", Composants: []Composant{{Sorte: Sonde, Nom: "HA", Cle: true}, {Sorte: Conteneur, Nom: "docker01/ha", Cle: true}, {Sorte: Conteneur, Nom: "docker01/z2m"}}},
		{Nom: "Nextcloud", Composants: []Composant{{Sorte: Sonde, Nom: "Nextcloud", Cle: true}, {Sorte: Machine, Nom: "pve1"}}},
		{Nom: "Sauvegardes", Composants: []Composant{{Sorte: Machine, Nom: "pve1", Cle: true}}},
		{Nom: "Stockage", Composants: []Composant{{Sorte: Machine, Nom: "nas", Cle: true}}},
		{Nom: "Réseau", Composants: []Composant{{Sorte: Machine, Nom: "opnsense", Cle: true}, {Sorte: Conteneur, Nom: "docker01/inconnu"}}},
	}
	got := map[string]EtatService{}
	for _, x := range Calculer(context.Background(), l, []alertes.Alerte{muet, disque}, []string{"AgentMuet"}, nil, services, time.Now()) {
		got[x.Nom] = x
	}
	attendus := map[string]int{"Domotique": Degrade, "Nextcloud": Panne, "Sauvegardes": Degrade, "Stockage": Panne, "Réseau": OK}
	for nom, etat := range attendus {
		if got[nom].Etat != etat {
			t.Errorf("%s : %d (%s), attendu %d — %+v", nom, got[nom].Etat, got[nom].Texte, etat, got[nom].Composants)
		}
	}
	if c := got["Domotique"].Composants; c[0].Texte != "OK · 41 ms" || c[2].Texte != "Non sain" {
		t.Errorf("composants : %+v", c)
	}
}

// Revue du 21/12 (SPEC § 274) : sonde en pause, et essais d'avant un
// changement de cible.
func TestCalculerSondesActives(t *testing.T) {
	const expr = `max by (sonde, instance, type, cible) (mirador_sonde_succes) or max by (sonde, instance, type, cible) (last_over_time(mirador_sonde_succes[65m]))`
	l := faux{expr: {
		e(0, "sonde", "Pause", "cible", "a"),
		e(0, "sonde", "Changee", "cible", "nouvelle"), e(1, "sonde", "Changee", "cible", "ancienne"),
	}}
	sondes := []essais.Sonde{{Nom: "Pause", Cible: "a", Pause: true}, {Nom: "Changee", Cible: "nouvelle"}}
	services := []Service{
		{Nom: "P", Composants: []Composant{{Sorte: Sonde, Nom: "Pause", Cle: true}}},
		{Nom: "C", Composants: []Composant{{Sorte: Sonde, Nom: "Changee", Cle: true}}},
	}
	x := Calculer(context.Background(), l, nil, nil, sondes, services, time.Now())
	if x[0].Etat != OK || x[0].Composants[0].Classe != "info" {
		t.Errorf("sonde en pause : %+v", x[0])
	}
	if x[1].Etat != Panne {
		t.Errorf("la nouvelle cible est en échec : %+v", x[1])
	}
}
