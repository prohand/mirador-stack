// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"errors"
	"math"
)

// Erreurs 5xx gardées 24 h (SPEC § 219.17) : réglage du serveur, coupé par
// défaut. L'agent ne sait pas s'il est coché (pas de nouvelle capacité :
// l'en-tête des capacités est plein) : il le demande au serveur par un
// envoi vide, toutes les 10 min, et ne garde rien en mémoire tant que la
// réponse est « 0 ». Coché : après chaque battement, les 5xx vues depuis
// l'envoi d'avant (200 au plus) partent au serveur.
const (
	// CheminTraficWebErreurs : POST, corps TraficWebErreurs ; réponse 204
	// avec l'en-tête EnteteWebErreurs. 404 : serveur trop ancien.
	CheminTraficWebErreurs = "/api/agent/v1/web/erreurs"
	// EnteteWebErreurs : « 1 » : garder les 5xx ; « 0 » (ou absent) : rien.
	EnteteWebErreurs = "X-Mirador-Web-Erreurs"
	// ErreursWebLignes : lignes par envoi au plus.
	ErreursWebLignes = 200
	// TailleErreursWeb : corps au plus (200 lignes de 400 octets environ).
	TailleErreursWeb = 128 << 10
)

// TraficWebErreurs : les réponses 5xx vues depuis l'envoi d'avant.
type TraficWebErreurs struct {
	Lignes []DirectLigne `json:"lignes"`
	// Perdues : 5xx vues mais pas envoyées (plus de 200 entre deux envois).
	Perdues int `json:"perdues,omitempty"`
}

// Valider : bornes, textes nettoyés, codes 500 à 599 seulement.
func (e *TraficWebErreurs) Valider() error {
	if len(e.Lignes) > ErreursWebLignes {
		return errors.New("trop de lignes")
	}
	if e.Perdues < 0 || e.Perdues > 100_000_000 {
		return errors.New("perdues hors bornes")
	}
	for i := range e.Lignes {
		l := &e.Lignes[i]
		if l.Code < 500 || l.Code > 599 || l.T <= 0 || math.IsNaN(l.Duree) || l.Duree < -1 || l.Duree > 1e6 || l.Octets < -1 || l.Octets > 1e15 || !l.origineValide() {
			return errors.New("ligne hors bornes")
		}
		l.Site, l.Methode, l.Client, l.Logiciel = texteDirect(l.Site), texteDirect(l.Methode), texteDirect(l.Client), texteDirect(l.Logiciel)
		l.Chemin = texteBorne(l.Chemin, DirectWebChemin)
	}
	return nil
}
