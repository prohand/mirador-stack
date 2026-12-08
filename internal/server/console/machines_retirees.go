// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"slices"
	"sync"
	"time"
)

// Machines supprimées encore présentes dans les métriques (retour du 08/12,
// SPEC § 160) : le tableau « Serveurs Linux » lit 24 h de données (filtre
// « Machine », comptes « Machines » et « Muettes »). Une machine supprimée y
// restait donc jusqu'à 24 h, et ses courbes jusqu'à la fin de la période
// affichée.
//
// Même méthode que pour les alertes (§ 156) : l'interface ne lit plus les
// séries dont l'étiquette « instance » n'est ni une machine du parc (tous
// statuts, équipements compris), ni l'ancien nom d'une machine renommée
// (son historique, § 18.23), ni le serveur lui-même. Les données restent
// sur le disque jusqu'à la fin de leur conservation (rien n'est effacé).
//
// Une machine qui vient d'arriver n'est pas encore dans la liste du moteur
// (relue toutes les 10 s) : elle ne doit pas être cachée. Un nom hors du
// parc n'est donc caché que s'il en est sorti depuis le démarrage du
// serveur (Supprimer, Renommer : effet immédiat), ou s'il n'a rien envoyé
// depuis 5 min (machine supprimée avant un redémarrage).
//
// Coût : la liste est refaite au plus toutes les 10 s, et seulement quand
// une page lit des métriques (lecture des noms stockés ; noms du parc tenus
// par le moteur d'alertes).
// Sans machine supprimée, rien n'est ajouté aux lectures.

// dureeRetirees : âge maximal de la liste (une machine supprimée disparaît
// en 10 s au plus ; tout de suite après « Supprimer » dans l'interface).
const dureeRetirees = 10 * time.Second

// silenceRetiree : sans donnée depuis ce délai, un nom hors du parc est
// une machine retirée (cas d'une suppression avant un redémarrage).
const silenceRetiree = 5 * time.Minute

type cacheRetirees struct {
	mu     sync.Mutex
	le     time.Time
	noms   []string
	pret   bool
	forcer bool
}

// machinesRetirees : noms d'instance présents dans les métriques qui ne
// sont plus des machines du parc. Erreur de lecture : liste vide (rien
// n'est caché à tort).
func (c *Console) machinesRetirees() []string {
	if c.opt.Metriques == nil {
		return nil
	}
	cr := &c.retirees
	cr.mu.Lock()
	defer cr.mu.Unlock()
	maintenant := time.Now()
	if cr.pret && !cr.forcer && maintenant.Sub(cr.le) < dureeRetirees {
		return slices.Clone(cr.noms)
	}
	cr.le, cr.pret, cr.forcer = maintenant, true, false
	cr.noms = c.lireRetirees(context.Background(), maintenant)
	return slices.Clone(cr.noms)
}

// oublierRetirees : à appeler après Supprimer / Renommer / Approuver.
func (c *Console) oublierRetirees() {
	c.retirees.mu.Lock()
	c.retirees.forcer = true
	c.retirees.mu.Unlock()
}

func (c *Console) lireRetirees(ctx context.Context, maintenant time.Time) []string {
	q, _, err := c.opt.Metriques.Interroger(0, maintenant.UnixMilli())
	if err != nil {
		return nil
	}
	stockes, _, err := q.LabelValues(ctx, etiquetteNom, nil)
	_ = q.Close()
	if err != nil || len(stockes) == 0 {
		return nil
	}
	// Noms du parc : ceux du moteur d'alertes (relus toutes les 10 s et
	// juste après Supprimer). Pas de lecture de la base ici : on est au
	// milieu d'une requête de métriques.
	if c.opt.Alertes == nil {
		return nil
	}
	connus := c.opt.Alertes.MachinesDuParc()
	if connus == nil {
		return nil // liste pas encore lue : rien n'est caché
	}
	for ancien := range c.anciensNoms() {
		connus[ancien] = true // historique d'une machine renommée
	}
	var candidats []string
	for _, v := range stockes {
		if v != "" && !connus[v] {
			candidats = append(candidats, v)
		}
	}
	if len(candidats) == 0 {
		return nil
	}
	// Sortis du parc pendant que le serveur tourne : cachés tout de suite.
	// Les autres : seulement s'ils n'envoient plus rien (une machine qui
	// vient d'arriver envoie déjà, mais le moteur ne la connaît pas encore).
	partis := c.opt.Alertes.MachinesParties()
	recents := map[string]bool{}
	q, _, err = c.opt.Metriques.Interroger(maintenant.Add(-silenceRetiree).UnixMilli(), maintenant.UnixMilli())
	if err != nil {
		return nil
	}
	vivants, _, err := q.LabelValues(ctx, etiquetteNom, nil)
	_ = q.Close()
	if err != nil {
		return nil
	}
	for _, v := range vivants {
		recents[v] = true
	}
	var out []string
	for _, v := range candidats {
		if partis[v] || !recents[v] {
			out = append(out, v)
		}
	}
	return out
}
