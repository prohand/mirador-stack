// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"errors"
	"slices"
)

// Requêtes d'attaque vues dans les journaux d'accès (SPEC § 355) : comptées
// par l'agent, envoyées après chaque battement. Comme les 5xx gardées 24 h,
// l'agent demande au serveur s'il les veut (envoi vide, toutes les 10 min).
const (
	// CheminAttaquesWeb : POST, corps AttaquesWeb ; réponse 204 avec
	// l'en-tête EnteteAttaquesWeb. 404 : serveur trop ancien.
	CheminAttaquesWeb = "/api/agent/v1/web/attaques"
	// EnteteAttaquesWeb : « 1 » : envoyer ; « 0 » (ou absent) : rien.
	EnteteAttaquesWeb = "X-Mirador-Web-Attaques"
	// MaxAttaquesWeb : lignes par envoi au plus.
	MaxAttaquesWeb = 200
	// TailleAttaquesWeb : corps au plus.
	TailleAttaquesWeb = 128 << 10
)

// GenresAttaque : ce que l'agent sait reconnaître.
var GenresAttaque = []string{"sql", "xss", "commande", "remontée", "fichier", "connexion"}

// AttaqueWeb : requêtes pareilles, comptées ensemble.
type AttaqueWeb struct {
	Genre  string `json:"genre"`
	Site   string `json:"site"`
	Chemin string `json:"chemin,omitempty"`
	Code   int    `json:"code"`
	Client string `json:"client,omitempty"`
	N      int    `json:"n"`
	// Servi : fichier sensible demandé et sans doute envoyé.
	Servi bool `json:"servi,omitempty"`
}

// AttaquesWeb : vues depuis l'envoi d'avant.
type AttaquesWeb struct {
	Lignes []AttaqueWeb `json:"lignes"`
}

// Valider : bornes, textes nettoyés, genres connus.
func (e *AttaquesWeb) Valider() error {
	if len(e.Lignes) > MaxAttaquesWeb {
		return errors.New("trop de lignes")
	}
	for i := range e.Lignes {
		a := &e.Lignes[i]
		if !slices.Contains(GenresAttaque, a.Genre) || a.Code < 0 || a.Code > 599 || a.N < 1 || a.N > 100_000_000 || a.Servi && a.Genre != "fichier" {
			return errors.New("ligne hors bornes")
		}
		a.Site, a.Client, a.Chemin = texteDirect(a.Site), texteDirect(a.Client), texteBorne(a.Chemin, DirectWebChemin)
	}
	return nil
}
