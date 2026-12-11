// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"errors"
	"time"
)

// Coupures d'envoi (SPEC § 195) : l'agent note quand ses envois de
// métriques échouent (début, fin, cause) et les envoie au serveur dès que
// la liaison revient. La fiche machine dit alors « coupé de 14:02 à 14:35 :
// délai dépassé vers le serveur » au lieu d'un simple trou dans les courbes.

// CheminCoupures : POST JSON (Coupures). 204 : reçu ; 404 : serveur
// d'avant le § 195 (l'agent n'insiste pas).
const CheminCoupures = "/api/agent/v1/coupures"

// Causes d'une coupure : codes fixes, traduits par le serveur (pas de
// texte libre venu de l'agent).
const (
	CauseDNS         = "dns"         // nom du serveur introuvable
	CauseRefus       = "refus"       // connexion refusée (rien n'écoute)
	CauseDelai       = "delai"       // pas de réponse dans le délai
	CauseInjoignable = "injoignable" // réseau injoignable (route, interface)
	CauseTLS         = "tls"         // certificat refusé, poignée de main TLS
	CauseProxy       = "proxy"       // proxy sortant injoignable ou refus
	CauseToken       = "token"       // token refusé (HTTP 401/403)
	CauseAdresse     = "adresse"     // adresse de la machine non autorisée (403)
	CauseHorloge     = "horloge"     // horloge trop décalée (HTTP 409)
	CauseLimite      = "limite"      // trop de requêtes, quota (HTTP 429)
	CauseOccupe      = "occupe"      // serveur occupé (HTTP 503 de mirador)
	CausePasserelle  = "passerelle"  // reverse proxy sans mirador derrière (502, 504)
	CauseHTTP        = "http"        // autre réponse HTTP (code dans HTTP)
	CauseReseau      = "reseau"      // autre erreur réseau
)

// CausesConnues : toutes les causes acceptées par le serveur.
var CausesConnues = map[string]bool{
	CauseDNS: true, CauseRefus: true, CauseDelai: true, CauseInjoignable: true, CauseTLS: true,
	CauseProxy: true, CauseToken: true, CauseAdresse: true, CauseHorloge: true, CauseLimite: true,
	CauseOccupe: true, CausePasserelle: true, CauseHTTP: true, CauseReseau: true,
}

// Bornes d'un envoi de coupures.
const (
	MaxCoupures      = 20 // coupures par envoi (et gardées par l'agent)
	MaxCausesCoupure = 3  // causes différentes notées par coupure
	// AgeMaxCoupure : une coupure finie depuis plus longtemps est refusée.
	AgeMaxCoupure = 30 * 24 * time.Hour
)

// Coupure : une période sans envoi réussi. Heures de l'agent (secondes).
type Coupure struct {
	Debut  int64    `json:"debut"`          // premier échec
	Fin    int64    `json:"fin"`            // premier envoi réussi ensuite
	Causes []string `json:"causes"`         // dans l'ordre d'apparition
	HTTP   int      `json:"http,omitempty"` // dernier code HTTP vu (0 : aucun)
	Echecs int      `json:"echecs"`         // envois en échec pendant la coupure
}

// Coupures : corps de CheminCoupures.
type Coupures struct {
	Coupures []Coupure `json:"coupures"`
}

// Valider : bornes et causes connues. maintenant : heure du serveur ; la
// fin peut avoir jusqu'à 10 min d'avance (horloge de l'agent).
func (c *Coupure) Valider(maintenant time.Time) error {
	switch {
	case c.Debut <= 0 || c.Fin <= c.Debut:
		return errors.New("dates invalides")
	case c.Fin > maintenant.Add(10*time.Minute).Unix():
		return errors.New("fin dans le futur")
	case c.Fin < maintenant.Add(-AgeMaxCoupure).Unix():
		return errors.New("coupure trop ancienne")
	case c.Fin-c.Debut > int64(AgeMaxCoupure/time.Second):
		return errors.New("coupure trop longue")
	case len(c.Causes) == 0 || len(c.Causes) > MaxCausesCoupure:
		return errors.New("causes invalides")
	case c.Echecs < 1 || c.Echecs > 1_000_000:
		return errors.New("nombre d'échecs invalide")
	case c.HTTP != 0 && (c.HTTP < 100 || c.HTTP > 599):
		return errors.New("code HTTP invalide")
	}
	for _, cause := range c.Causes {
		if !CausesConnues[cause] {
			return errors.New("cause inconnue")
		}
	}
	return nil
}
