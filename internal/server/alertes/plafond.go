// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

// Nombre d'alertes borné (SPEC § 308).
//
// Une alerte est ouverte par série : une machine qui invente des séries en
// ouvrait des milliers. Deux limites, chacune par règle ET par machine qui
// envoie, pour qu'une machine ne prenne jamais la place d'une autre :
//   - alertes en même temps : au-delà, une seule alerte dit qu'il y en a trop ;
//   - historique : les plus anciennes alertes terminées sont effacées.
const (
	maxOuvertes = 500 // comme un webhook (entrants.OuvertesMax)
	// Historique d'une règle pour une machine (180 jours : plus de 10 par
	// jour). Sans machine connue (règle qui regroupe le parc), ou webhooks :
	// partagé, donc plus large.
	maxHistorique       = 2000
	maxHistoriqueCommun = 20_000
	// L'historique est compté une fois toutes les pasHistorique alertes.
	pasHistorique = 200
)

// etqPlafond : étiquette de l'alerte « trop d'alertes ».
const etqPlafond = "plafond"

// emetteurDe : machine qui a envoyé la série d'une alerte (le collecteur, ou
// la machine elle-même). Vide : règle qui ne garde pas cette étiquette ; on ne
// sait pas à qui compter l'alerte, elle n'est pas limitée.
func emetteurDe(etq labels.Labels) string {
	if c := etq.Get("collecteur"); c != "" {
		return c
	}
	return etq.Get("instance")
}

// seulementWebhooks : règle qui ne lit que les alertes reçues par webhook
// (écrites par le serveur, et déjà limitées à 500 par webhook).
func seulementWebhooks(e parser.Expr) bool {
	noms := metriquesLues(e)
	for _, n := range noms {
		if !strings.HasPrefix(n, "mirador_webhook_") {
			return false
		}
	}
	return len(noms) > 0
}

// plafond : compte des alertes d'une règle, par émetteur, pendant une
// évaluation. nil : pas de limite.
type plafond struct{ enCours, refusees map[string]int }

// nouveauPlafond (sous verrou).
func (r *etatRegle) nouveauPlafond() *plafond {
	if seulementWebhooks(r.expr) {
		return nil
	}
	p := &plafond{enCours: map[string]int{}, refusees: map[string]int{}}
	for _, a := range r.alertes {
		p.enCours[emetteurDe(a.Etiquettes)]++
	}
	return p
}

// accepter : une alerte de plus pour cet émetteur ? Refusée, elle est comptée.
func (p *plafond) accepter(etq labels.Labels) bool {
	if p == nil {
		return true
	}
	e := emetteurDe(etq)
	if e != "" && p.enCours[e] >= maxOuvertes {
		p.refusees[e]++
		return false
	}
	p.enCours[e]++
	return true
}

// etiquettesPlafond : étiquettes de l'alerte « trop d'alertes » d'un émetteur.
func etiquettesPlafond(emetteur string, r *Regle) labels.Labels {
	return etiquettesAlerte(labels.FromStrings("instance", emetteur, etqPlafond, "oui"), r)
}

// resumePlafond : traduit à l'affichage (catalogue, messages.go).
func resumePlafond(emetteur, regle string) string {
	return emetteur + " : trop d'alertes en même temps, les suivantes ne sont pas ouvertes (règle " + regle + ")"
}

// cleHistorique : à qui appartient une ligne d'historique.
type cleHistorique struct{ regle, emetteur string }

// limiterHistorique (sous verrou) : inserees = alertes écrites à ce tour.
func (m *Moteur) limiterHistorique(ctx context.Context, inserees []*Alerte) error {
	if m.historique == nil {
		m.historique = map[cleHistorique]int{}
	}
	for _, a := range inserees {
		m.historique[cleHistorique{a.Regle, emetteurDe(a.Etiquettes)}]++
	}
	for k, n := range m.historique {
		if n < pasHistorique {
			continue
		}
		garder := maxHistorique
		if r := m.regles[k.regle]; k.emetteur == "" || r != nil && seulementWebhooks(r.expr) {
			garder = maxHistoriqueCommun
		}
		if _, err := m.opt.DB.ExecContext(ctx, `DELETE FROM alertes WHERE id IN (
			SELECT id FROM alertes WHERE regle = ? AND etat = 'resolue'
				AND COALESCE(json_extract(etiquettes, '$.collecteur'), json_extract(etiquettes, '$.instance'), '') = ?
			ORDER BY id DESC LIMIT -1 OFFSET ?)`, k.regle, k.emetteur, garder); err != nil {
			return err
		}
		delete(m.historique, k)
	}
	return nil
}
