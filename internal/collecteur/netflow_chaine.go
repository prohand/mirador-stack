// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/collecteur/netflow"
	"mirador-stack/internal/protocole"
)

// NetFlow du collecteur (SPEC § 146) : écoute UDP (adresse privée) →
// octets par adresse et par minute → résumé (protocole.TraficResume) posté
// chaque minute sur protocole.CheminTrafic avec le token du collecteur.

// NetFlow : état du NetFlow dans le collecteur.
type NetFlow struct {
	journal *slog.Logger
	serveur *netflow.Serveur
	exp     *netflow.Expediteur
	reessai time.Duration // attente avant de rouvrir une écoute en échec (0 : reessaiEcoute)
}

// NouveauNetFlow prépare le NetFlow si la configuration le demande (nil
// sinon). Un exportateur dont l'équipement n'est pas (ou plus) rattaché au
// collecteur est ignoré : le serveur refuserait ses résumés.
func NouveauNetFlow(cfg config.Agent, token string, journal *slog.Logger) (*NetFlow, error) {
	nc := cfg.Collecteur.NetFlow
	if nc == nil {
		return nil, nil
	}
	if cfg.Serveur == "" {
		return nil, errors.New("netflow : MIRADOR_SERVEUR absent (adresse d'envoi des résumés inconnue)")
	}
	rattache := map[string]bool{}
	for _, e := range cfg.Collecteur.Equipements {
		rattache[e] = true
	}
	var exps []config.Exportateur
	for _, e := range nc.Exportateurs {
		if len(rattache) > 0 && !rattache[e.Machine] {
			journal.Warn("netflow : exportateur ignoré (équipement non rattaché à ce collecteur)", "adresse", e.Adresse, "equipement", e.Machine)
			continue
		}
		exps = append(exps, e)
	}
	n := &NetFlow{journal: journal}
	// File : 10 résumés par exportateur (revue du 16/12, SPEC § 230.3).
	n.exp = &netflow.Expediteur{URL: cfg.Serveur + protocole.CheminTrafic, Token: token,
		Entetes: cfg.EntetesMachine(map[string]string{}), Journal: journal, Exportateurs: len(exps)}
	var err error
	n.serveur, err = netflow.Nouveau(netflow.Options{Ecoute: nc.Ecoute, Exportateurs: exps, Sortie: n.exp.Ajouter, Journal: journal})
	if err != nil {
		return nil, err
	}
	return n, nil
}

// PartagerRefus : le NetFlow suit le même « token refusé » que les autres
// envois (revue du 29/11, A6). À appeler avant Tourner.
func (n *NetFlow) PartagerRefus(r *envoi.Refus) {
	if n == nil {
		return
	}
	n.exp.Refus = r
}

// Tourner : écoute et envoi jusqu'à l'arrêt de ctx. Écoute impossible
// (adresse pas encore posée, port refusé…) : nouvel essai toutes les 30 s,
// erreur écrite une fois.
func (n *NetFlow) Tourner(ctx context.Context) {
	if n == nil {
		return
	}
	go n.exp.Tourner(ctx)
	reessai := n.reessai
	if reessai <= 0 {
		reessai = reessaiEcoute
	}
	derniere := ""
	for {
		err := n.serveur.Tourner(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil && err.Error() != derniere {
			derniere = err.Error()
			n.journal.Error("netflow : écoute impossible ou arrêtée, nouvel essai toutes les 30 s", "erreur", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(reessai):
		}
	}
}

// Collecteur de mesures du NetFlow.
func (n *NetFlow) Nom() string { return "netflow" }
func (n *NetFlow) Lent() bool  { return false }

// Collecter : séries mirador_collecteur_netflow_* (page du collecteur,
// « Santé de mirador »).
func (n *NetFlow) Collecter(b *metrics.Batch) error {
	b.Add("mirador_collecteur_netflow_ecoute", bool01(n.serveur.Ouverte()))
	e := n.serveur.Etat()
	for eq, x := range e.Paquets {
		b.Add("mirador_collecteur_netflow_paquets_total", float64(x), metrics.L("equipement", eq))
	}
	for eq, x := range e.Flux {
		b.Add("mirador_collecteur_netflow_flux_recus_total", float64(x), metrics.L("equipement", eq))
	}
	for _, m := range netflow.Motifs {
		b.Add("mirador_collecteur_netflow_refus_total", float64(e.Refus[m]), metrics.L("motif", m))
	}
	for _, m := range netflow.MotifsIgnores {
		b.Add("mirador_collecteur_netflow_flux_ignores_total", float64(e.Ignores[m]), metrics.L("motif", m))
	}
	b.Add("mirador_collecteur_netflow_flux_total", float64(e.Comptes))
	b.Add("mirador_collecteur_netflow_sans_modele_total", float64(e.SansModele))
	b.Add("mirador_collecteur_netflow_modeles", float64(e.Modeles))
	b.Add("mirador_collecteur_netflow_lignes_perdues_total", float64(e.LignesPerdues))
	b.Add("mirador_collecteur_netflow_adresses", float64(e.Suivies))
	b.Add("mirador_collecteur_netflow_file", float64(n.exp.EnFile()))
	b.Add("mirador_collecteur_netflow_resumes_total", float64(n.exp.Envoyes.Load()), metrics.L("result", "ok"))
	b.Add("mirador_collecteur_netflow_resumes_total", float64(n.exp.Echecs.Load()), metrics.L("result", "error"))
	b.Add("mirador_collecteur_netflow_resumes_total", float64(n.exp.Rejetes.Load()), metrics.L("result", "rejected"))
	b.Add("mirador_collecteur_netflow_resumes_total", float64(n.exp.Perdus.Load()), metrics.L("result", "dropped"))
	return nil
}
