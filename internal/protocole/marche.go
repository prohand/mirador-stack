// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"errors"
	"time"
	"unicode"
	"unicode/utf8"
)

// Erreurs de l'agent et du collecteur (SPEC § 559) : arrêts que personne n'a
// demandés, et tâches tombées sur une erreur puis relancées seules. Envoyées
// après un battement ; la fiche machine les montre avec leur cause, et une
// alerte part quand le programme plante en boucle.

// CheminMarche : POST JSON (Marche). 204 : reçu ; 404 : serveur d'avant le
// § 559 (l'agent n'insiste pas).
const CheminMarche = "/api/agent/v1/marche"

// Causes d'un incident : codes fixes, traduits par le serveur.
const (
	IncidentErreur  = "erreur"  // plantage, avec la trace de Go
	IncidentMachine = "machine" // la machine s'est arrêtée sans prévenir
	IncidentInconnu = "inconnu" // arrêté net : mémoire, kill -9…
	IncidentTache   = "tache"   // une seule tâche, relancée seule
)

// Bornes.
const (
	MaxIncidents     = 20 // par envoi
	maxTexteMarche   = 300
	maxNomTache      = 120
	AgeMaxIncident   = 30 * 24 * time.Hour
	AvanceIncident   = 10 * time.Minute // horloge de l'agent
	DureeMaxIncident = 366 * 24 * time.Hour
)

// Incident : un arrêt imprévu ou une tâche en erreur. Heures de l'agent.
type Incident struct {
	Cause   string `json:"cause"`
	Le      int64  `json:"le"`
	Repris  int64  `json:"repris,omitempty"`  // arrêt : démarrage suivant
	Tache   string `json:"tache,omitempty"`   // IncidentTache : « SNMP : switch »
	Detail  string `json:"detail,omitempty"`  // « panic: runtime error: … (collecteur/unifi.lire) »
	Version string `json:"version,omitempty"` // version arrêtée
}

// Marche : corps de CheminMarche.
type Marche struct {
	Incidents []Incident `json:"incidents"`
}

func texteSimple(s string, max int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Valider : bornes, causes connues, textes d'une ligne.
func (i *Incident) Valider(maintenant time.Time) error {
	futur := maintenant.Add(AvanceIncident).Unix()
	switch i.Cause {
	case IncidentErreur, IncidentMachine, IncidentInconnu:
		if i.Repris < i.Le || i.Repris > futur || i.Repris-i.Le > int64(DureeMaxIncident/time.Second) || i.Tache != "" {
			return errors.New("arrêt invalide")
		}
	case IncidentTache:
		if i.Tache == "" || i.Repris != 0 {
			return errors.New("tâche invalide")
		}
	default:
		return errors.New("cause inconnue")
	}
	fin := max(i.Le, i.Repris)
	switch {
	case i.Le <= 0 || i.Le > futur || fin < maintenant.Add(-AgeMaxIncident).Unix():
		return errors.New("date invalide")
	case !texteSimple(i.Tache, maxNomTache) || !texteSimple(i.Detail, maxTexteMarche) || !texteSimple(i.Version, 60):
		return errors.New("texte invalide")
	}
	return nil
}
