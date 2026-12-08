// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"maps"

	"github.com/prometheus/prometheus/model/labels"
)

// Machines supprimées ou renommées (retour du 08/12, SPEC § 156) : leurs
// alertes restaient ouvertes. Exemple : AgentMuet lit node_uname_info sur
// 24 h (lag(…[1d])). L'ancien nom (ou la machine supprimée) gardait donc une
// série « muette » pendant 24 h, et l'alerte avec.
//
// Même méthode que pour les sondes (sondes.go, SPEC § 148) :
//   - le moteur connaît les noms des machines du parc (tous statuts) ;
//   - une série ou une alerte dont l'étiquette « instance » n'est plus un
//     nom du parc est ignorée, et son alerte se ferme tout de suite ;
//   - après Supprimer / Renommer, la console appelle MachinesChangees ;
//   - changement venu d'ailleurs : vu en 10 s au plus (Boucle).
//
// Sûr : l'ingestion impose « instance » = nom de la machine (ou d'un
// équipement rattaché, qui est aussi une machine du parc). Les séries du
// serveur lui-même portent « mirador-server » : l'appelant l'ajoute à la
// liste. Liste illisible : l'ancienne est gardée (rien n'est fermé à tort).
// Coût : une lecture des noms (petite table) toutes les 10 s.

// chargerMachines relit les noms des machines. Renvoie true si la liste a
// changé. En cas d'erreur, l'ancienne liste est gardée.
func (m *Moteur) chargerMachines(ctx context.Context) bool {
	if m.opt.Machines == nil {
		return false
	}
	noms, err := m.opt.Machines(ctx)
	if err != nil {
		m.opt.Journal.Warn("lecture des machines", "erreur", err)
		return false
	}
	if noms == nil {
		noms = map[string]bool{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.machines != nil && maps.Equal(m.machines, noms) {
		return false
	}
	// Noms sortis du parc (supprimés, anciens noms) : notés ; un nom qui
	// revient (machine recréée) n'est plus « parti ».
	for nom := range m.machines {
		if !noms[nom] {
			if m.partis == nil {
				m.partis = map[string]bool{}
			}
			m.partis[nom] = true
		}
	}
	for nom := range noms {
		delete(m.partis, nom)
	}
	m.machines = noms
	m.parc.Store(&copieParc{machines: maps.Clone(noms), partis: maps.Clone(m.partis)})
	return true
}

// machineRetiree (sous verrou) : l'étiquette « instance » n'est plus un nom
// du parc (machine supprimée, ou ancien nom d'une machine renommée). Sans
// étiquette « instance » ou liste inconnue : false.
func (m *Moteur) machineRetiree(etq labels.Labels) bool {
	if m.machines == nil {
		return false
	}
	nom := etq.Get("instance")
	return nom != "" && !m.machines[nom]
}

// retiree (sous verrou) : sonde ou machine qui n'existe plus. Ses données
// ne reviendront pas : l'alerte se ferme sans « garder » ni attente.
func (m *Moteur) retiree(etq labels.Labels) bool {
	return m.sondeRetiree(etq) || m.machineRetiree(etq)
}

// MachinesDuParc : copie de la liste des noms du parc (plus le serveur),
// pour l'interface (SPEC § 160). nil : liste pas encore lue.
// Sans le verrou du moteur : appelée au milieu des lectures de métriques.
func (m *Moteur) MachinesDuParc() map[string]bool {
	p := m.parc.Load()
	if p == nil {
		return nil
	}
	return maps.Clone(p.machines)
}

// MachinesParties : noms sortis du parc depuis le démarrage du serveur
// (copie). Sert à l'interface pour cacher tout de suite une machine
// supprimée (SPEC § 160).
// Sans le verrou du moteur (voir MachinesDuParc).
func (m *Moteur) MachinesParties() map[string]bool {
	p := m.parc.Load()
	if p == nil {
		return nil
	}
	return maps.Clone(p.partis)
}

// MachinesChangees : à appeler après la suppression ou le renommage d'une
// machine. Ses alertes se ferment tout de suite, avant le retour à la page.
func (m *Moteur) MachinesChangees(ctx context.Context) {
	if m.chargerMachines(ctx) {
		m.fermerRetirees(ctx)
	}
}
