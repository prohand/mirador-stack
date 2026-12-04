// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"maps"

	"github.com/prometheus/prometheus/model/labels"
)

// Sondes supprimées (retour du 04/12) : la dernière valeur d'une série reste
// lisible 5 min (LookbackDelta). Sans ce tri, l'alerte d'une sonde supprimée
// restait affichée (vue d'ensemble, Alertes) jusqu'à 5 min, et celle du
// certificat jusqu'à 15 min (rythme de sa règle). Maintenant :
//   - à la suppression, la page Sondes appelle SondesChangees : fin tout de suite ;
//   - pendant les 5 min suivantes, les séries de la sonde sont ignorées
//     (sinon l'alerte reviendrait à l'évaluation suivante) ;
//   - sondes changées par un autre chemin : vu en 10 s au plus (Boucle).
// Coût : une lecture du réglage « sondes » (petit JSON) toutes les 10 s.

// chargerSondes relit la liste des sondes. Renvoie true si elle a changé.
// En cas d'erreur, l'ancienne liste est gardée (rien n'est fermé à tort).
func (m *Moteur) chargerSondes(ctx context.Context) bool {
	if m.opt.Sondes == nil {
		return false
	}
	noms, err := m.opt.Sondes(ctx)
	if err != nil {
		m.opt.Journal.Warn("lecture des sondes", "erreur", err)
		return false
	}
	if noms == nil {
		noms = map[string]bool{} // aucune sonde : toutes les séries « sonde » sont orphelines
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sondes != nil && maps.Equal(m.sondes, noms) {
		return false
	}
	m.sondes = noms
	return true
}

// sondeRetiree (sous verrou) : l'alerte ou la série porte une sonde qui
// n'existe plus. Sans étiquette « sonde » ou liste inconnue : false.
func (m *Moteur) sondeRetiree(etq labels.Labels) bool {
	if m.sondes == nil {
		return false
	}
	nom := etq.Get("sonde")
	return nom != "" && !m.sondes[nom]
}

// fermerSondesRetirees : fin immédiate des alertes des sondes qui n'existent
// plus (actives : notification de fin, comme pour une règle retirée ; en
// attente : effacées sans bruit).
func (m *Moteur) fermerSondesRetirees(ctx context.Context) {
	t := m.opt.Maintenant()
	var evs []Evenement
	m.mu.Lock()
	for _, r := range m.regles {
		for h, a := range r.alertes {
			if !m.sondeRetiree(a.Etiquettes) {
				continue
			}
			if a.Etat == Active {
				evs = append(evs, m.resoudre(a, t))
			} else {
				a.Etat = ""
				m.resolues = append(m.resolues, a)
			}
			delete(r.alertes, h)
		}
	}
	m.mu.Unlock()
	m.ecrire(ctx)
	m.envoyer(evs)
}

// SondesChangees : à appeler après l'enregistrement de la liste des sondes
// (ajout, modification, suppression). Les alertes des sondes supprimées ou
// renommées se ferment tout de suite, avant le retour à la page.
func (m *Moteur) SondesChangees(ctx context.Context) {
	if m.chargerSondes(ctx) {
		m.fermerSondesRetirees(ctx)
	}
}
