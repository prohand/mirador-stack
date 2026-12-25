// SPDX-License-Identifier: GPL-3.0-or-later

package checks

import (
	"encoding/json"
	"log/slog"
	"maps"
	"mirador-stack/internal/atomique"
	"os"
	"path/filepath"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/anciens"
)

// Garde du « contient » des checks http (revue de sécurité du 28/11, M4).
//
// Un check http avec « contient » répond oui ou non : le texte est-il dans
// la page ? Un serveur compromis pourrait s'en servir comme d'un oracle et
// lire une page du LAN morceau par morceau en changeant le texte attendu à
// chaque configuration. Deux garde-fous, décidés sur la machine :
//   - « MIRADOR_CHECKS_CONTIENT=non » dans le fichier local (root) : ces
//     checks ne sont jamais faits ;
//   - sinon, un « contient » nouveau ou changé n'est pris en compte qu'une
//     heure au moins après le précédent changement accepté (l'ancien texte
//     reste en service en attendant ; un check nouveau attend). L'état est
//     gardé sur disque : l'agent redémarre à chaque configuration reçue.
//
// Un check retiré puis remis avec le même texte repart tout de suite : les
// textes déjà acceptés restent en mémoire 30 jours (paquet anciens).
//
// Coût : un petit fichier JSON (50 entrées en service et 50 anciennes au
// plus), relu au démarrage, réécrit seulement quand il change.

// DelaiContient : délai minimal entre deux changements de « contient ».
const DelaiContient = time.Hour

// Options : réglages locaux du moteur.
type Options struct {
	// SansContient : MIRADOR_CHECKS_CONTIENT=non (checks avec « contient »
	// jamais faits).
	SansContient bool
	// FichierContient : état du délai entre deux changements ("" : pas de
	// délai, configuration locale seule, sans serveur).
	FichierContient string
	Journal         *slog.Logger
	// Docker : adresse du relais Docker de la configuration (MIRADOR_DOCKER) :
	// refusée aux checks http et tcp (SPEC § 181 (revue du 10/12), reseau.go).
	Docker string
}

// FichierContient : fichier d'état, rangé à côté de la configuration
// distante gardée ("" sans elle).
func FichierContient(fichierConfigDistante string) string {
	if fichierConfigDistante == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(fichierConfigDistante), "checks-contient.json")
}

// etatContient : textes attendus acceptés et date du dernier changement.
type etatContient struct {
	Le      int64             `json:"le"`      // dernier changement accepté (secondes Unix)
	Valeurs map[string]string `json:"valeurs"` // check → texte attendu accepté
	// Anciens : textes acceptés de checks qui ne sont plus demandés.
	Anciens map[string]anciens.Garde[string] `json:"anciens,omitempty"`
}

// cleContient : un check (changer de cible compte comme un changement).
func cleContient(c config.Check) string {
	return c.Type + "|" + c.Nom + "|" + c.Modele + "|" + c.Cible
}

// filtrerContient : checks à faire. eff a la longueur de recus ; actifs[i]
// faux : check mis de côté. revoir : heure où un changement en attente
// pourra être accepté (zéro : rien en attente).
//
// Revue du 16/12, SPEC § 230 : chaque « contient » nouveau ou changé
// compte pour un changement. Avant, tous les textes changés dans la même
// configuration passaient d'un coup à la fin du délai : un serveur
// compromis pouvait poser 50 questions par heure (une par check) au lieu
// d'une. Maintenant, un seul texte nouveau ou changé est accepté par
// heure, dans l'ordre de la liste ; les autres attendent leur tour (l'ancien
// texte reste en service, un check nouveau attend). Seule exception : la
// toute première fois (aucun changement encore accepté sur la machine),
// tout est accepté d'un coup (installation).
func filtrerContient(recus []config.Check, etat etatContient, maintenant time.Time) (eff []config.Check, actifs []bool, nouvel etatContient, revoir time.Time) {
	eff = append([]config.Check(nil), recus...)
	actifs = make([]bool, len(recus))
	for i := range actifs {
		actifs[i] = true
	}
	premier := etat.Le == 0
	// Horloge revenue en arrière (date future) : le délai est compté comme passé.
	ecart := maintenant.Sub(time.Unix(etat.Le, 0))
	permis := premier || ecart >= DelaiContient || ecart < 0 // un changement peut passer
	nouvel = etatContient{Le: etat.Le, Valeurs: map[string]string{}}
	connus := anciens.Connus(etat.Valeurs, etat.Anciens, maintenant)
	enAttente := false
	for i, c := range recus {
		if c.Contient == "" {
			continue
		}
		cle := cleContient(c)
		if _, deja := nouvel.Valeurs[cle]; deja {
			// Même check en double : le premier décide (pas de question en plus).
			eff[i].Contient = nouvel.Valeurs[cle]
			continue
		}
		ancien, connu := connus[cle]
		switch {
		case connu && ancien == c.Contient:
			// rien de changé
		case permis:
			// Changement accepté : il compte pour toute l'heure qui suit.
			nouvel.Le = maintenant.Unix()
			permis = premier
		case connu:
			eff[i].Contient = ancien // l'ancien texte reste en service
			enAttente = true
		default:
			actifs[i] = false // check nouveau : il attend
			enAttente = true
			continue
		}
		nouvel.Valeurs[cle] = eff[i].Contient
	}
	nouvel.Anciens = anciens.Suite(etat.Anciens, etat.Valeurs, nouvel.Valeurs, maintenant, config.MaxChecks)
	if enAttente {
		revoir = time.Unix(nouvel.Le, 0).Add(DelaiContient)
	}
	return eff, actifs, nouvel, revoir
}

// lireEtatContient : état gardé (vide s'il manque ou s'il est illisible).
func lireEtatContient(chemin string) etatContient {
	var e etatContient
	if b, err := os.ReadFile(chemin); err == nil { // #nosec G304 -- chemin fixé par l'agent (dossier de la configuration distante)
		_ = json.Unmarshal(b, &e)
	}
	return e
}

// ecrireEtatContient : écriture atomique avec fsync (0600, paquet atomique).
func ecrireEtatContient(chemin string, e etatContient) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return atomique.Ecrire(chemin, b, 0o600)
}

// appliquerContient : liste effective du moteur (au démarrage, puis à
// l'heure où un changement en attente devient permis).
func (m *Moteur) appliquerContient(maintenant time.Time) {
	m.eff = append([]config.Check(nil), m.checks...)
	m.actifs = make([]bool, len(m.checks))
	m.revoir = time.Time{}
	for i := range m.actifs {
		m.actifs[i] = true
	}
	if m.opt.SansContient {
		n := 0
		for i, c := range m.checks {
			if c.Contient != "" {
				m.actifs[i] = false
				n++
			}
		}
		if n > 0 && m.opt.Journal != nil {
			m.opt.Journal.Warn("checks avec « contient » ignorés (MIRADOR_CHECKS_CONTIENT=non)", "nombre", n)
		}
		return
	}
	if m.opt.FichierContient == "" {
		return
	}
	etat := lireEtatContient(m.opt.FichierContient)
	var nouvel etatContient
	m.eff, m.actifs, nouvel, m.revoir = filtrerContient(m.checks, etat, maintenant)
	if nouvel.Le != etat.Le || !maps.Equal(nouvel.Valeurs, etat.Valeurs) || !maps.Equal(nouvel.Anciens, etat.Anciens) {
		if err := ecrireEtatContient(m.opt.FichierContient, nouvel); err != nil && m.opt.Journal != nil {
			m.opt.Journal.Warn("checks : état du « contient » non enregistré", "erreur", err)
		}
	}
	if !m.revoir.IsZero() && m.opt.Journal != nil {
		m.opt.Journal.Warn("checks : « contient » nouveau ou changé mis de côté (un changement par heure au plus)",
			"jusqu_a", m.revoir.Format(time.RFC3339))
	}
}
