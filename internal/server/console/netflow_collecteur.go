// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/server/flotte"
)

// NetFlow d'un collecteur dans l'interface (SPEC § 146) : interface
// d'écoute (port 2055 imposé) et exportateurs (adresse du pare-feu →
// équipement), réglés comme le syslog : carte de l'onglet « Collecte »,
// configuration distante du collecteur (clé collecteur.netflow).
//
// Coût : 3 requêtes instantanées par affichage de la page du collecteur
// (écoute, flux sur 1 h, refus sur 24 h), passées par le cache de la
// console.

// vueNetFlow : carte « NetFlow » de l'onglet « Collecte ».
type vueNetFlow struct {
	// Capable : le collecteur annonce la capacité « netflow » (un plus
	// ancien refuserait toute sa configuration avec la clé).
	Capable      bool
	Regle        bool
	Ecoute       string
	Port         int
	Adresses     []choixAdresse
	Exportateurs []config.Exportateur
	// Case d'état.
	Etat, Classe, Detail string
	Refus24h             int
}

// netflowDe : réglages et état (cfg : configuration effective, peut être nil).
func (c *Console) netflowDe(ctx context.Context, col flotte.InfoMachine, cfg *config.Collecteur, t time.Time) vueNetFlow {
	v := vueNetFlow{Capable: flotte.ACapacite(col.Capacites, config.CapaciteNetFlow), Port: config.PortNetFlow,
		Etat: "Pas réglé", Detail: "bande passante par adresse vue par le pare-feu"}
	ip := ""
	if cfg != nil && cfg.NetFlow != nil {
		v.Regle, v.Ecoute, v.Exportateurs = true, cfg.NetFlow.Ecoute, cfg.NetFlow.Exportateurs
		if h, _, err := net.SplitHostPort(v.Ecoute); err == nil {
			ip = h
		}
	}
	v.Adresses = c.adressesCollecteur(ctx, col.Nom, ip, t)
	if !v.Regle {
		if !v.Capable {
			v.Detail = "collecteur à mettre à jour d'abord"
		}
		return v
	}
	inst := `instance=` + strconv.Quote(col.Nom)
	ouverte := c.parEtiquette(ctx, `max(last_over_time(mirador_collecteur_netflow_ecoute{`+inst+`}[10m]))`, t)
	fluxH := c.parEtiquette(ctx, `sum(increase(mirador_collecteur_netflow_flux_total{`+inst+`}[1h]))`, t)
	for _, x := range c.parEtiquette(ctx, `sum(increase(mirador_collecteur_netflow_refus_total{`+inst+`}[24h]))`, t) {
		v.Refus24h = int(math.Round(x))
	}
	o, vu := ouverte[""]
	n := fluxH[""]
	switch {
	case !vu:
		v.Etat, v.Classe, v.Detail = "En attente", "", "le collecteur n'a pas encore envoyé l'état de l'écoute"
	case o < 1:
		v.Etat, v.Classe, v.Detail = "Écoute fermée", "erreur", "port 2055 refusé ? relancer le script d'installation du collecteur (journal du collecteur)"
	case n < 1:
		v.Etat, v.Classe, v.Detail = "Rien reçu", "attention", v.Ecoute+" · aucun flux depuis 1 h (réglages d'OPNsense ?)"
	default:
		v.Etat, v.Classe, v.Detail = "Reçu", "ok", fmt.Sprintf("%s · %.0f flux/h", v.Ecoute, n)
	}
	return v
}

// postNetFlow : actions de la carte (code 2FA ou mode administration).
func (c *Console) postNetFlow(q *req, m flotte.InfoMachine, action string) (string, error) {
	ctx := q.r.Context()
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	portee := "machine:" + strconv.FormatInt(m.ID, 10)
	switch action {
	case "netflow":
		if !flotte.ACapacite(m.Capacites, config.CapaciteNetFlow) {
			return "", errors.New("netflow : ce collecteur ne connaît pas encore le NetFlow : le mettre à jour d'abord")
		}
		// Écoute : interface cochée (port 2055 imposé), ou adresse tapée
		// (collecteur qui n'a pas encore envoyé ses adresses).
		hote := f("ecoute_ip")
		if hote == "" {
			hote = f("ecoute")
			if h, _, err := net.SplitHostPort(hote); err == nil {
				hote = h
			}
		}
		if hote == "" {
			return "", errors.New("netflow : cocher l'interface d'écoute du collecteur")
		}
		ecoute := net.JoinHostPort(hote, strconv.Itoa(config.PortNetFlow))
		err := c.modifierNetFlow(q, m, true, func(n *config.NetFlow) error {
			n.Ecoute = ecoute
			return nil
		})
		return "NetFlow enregistré : le collecteur ouvre l'écoute UDP " + ecoute + " (moins d'une minute)", err
	case "exportateur_ajouter", "exportateur_retirer":
		adresse := f("exportateur_adresse")
		if adresse == "" {
			return "", errors.New("exportateur : adresse IP du pare-feu attendue")
		}
		if action == "exportateur_retirer" {
			err := c.modifierNetFlow(q, m, false, func(n *config.NetFlow) error {
				garde := n.Exportateurs[:0]
				for _, e := range n.Exportateurs {
					if e.Adresse != adresse {
						garde = append(garde, e)
					}
				}
				n.Exportateurs = garde
				return nil
			})
			return "exportateur " + adresse + " retiré", err
		}
		machine := f("machine")
		noms, err := nomsEquipements(ctx, c, m.ID)
		if err != nil {
			return "", err
		}
		if !slices.Contains(noms, machine) {
			return "", fmt.Errorf("exportateur : %q n'est pas un équipement rattaché à ce collecteur (le rattacher d'abord : bloc « Équipements relevés »)", machine)
		}
		err = c.modifierNetFlow(q, m, false, func(n *config.NetFlow) error {
			// Même adresse : l'exportateur change d'équipement (pas de doublon).
			garde := n.Exportateurs[:0]
			for _, e := range n.Exportateurs {
				if e.Adresse != adresse {
					garde = append(garde, e)
				}
			}
			n.Exportateurs = append(garde, config.Exportateur{Adresse: adresse, Machine: machine})
			return nil
		})
		return "exportateur " + adresse + " → " + machine + " ajouté : le collecteur l'accepte tout de suite", err
	case "netflow_retirer":
		err := flotte.ModifierConfig(ctx, c.db, portee, func(doc map[string]any) {
			if col, ok := doc["collecteur"].(map[string]any); ok {
				delete(col, "netflow")
				if len(col) == 0 {
					delete(doc, "collecteur")
				} else {
					doc["collecteur"] = col
				}
			}
		}, q.qui(), q.t)
		return "NetFlow arrêté sur ce collecteur", err
	}
	return "", errors.New("action inconnue")
}

// modifierNetFlow : change le bloc netflow rangé sans toucher au reste ;
// contrôlé comme le collecteur le contrôlera. creer : bloc créé s'il
// n'existe pas (sinon l'écoute doit être réglée d'abord).
func (c *Console) modifierNetFlow(q *req, m flotte.InfoMachine, creer bool, changer func(n *config.NetFlow) error) error {
	return flotte.ModifierConfigSi(q.r.Context(), c.db, "machine:"+strconv.FormatInt(m.ID, 10), func(doc map[string]any) error {
		col := lireCollecteurPortee(doc)
		var n config.NetFlow
		if ancien, ok := col["netflow"].(map[string]any); ok {
			brut, _ := json.Marshal(ancien)
			if err := json.Unmarshal(brut, &n); err != nil {
				return err
			}
		} else if !creer {
			return errors.New("netflow : choisir d'abord l'interface d'écoute du collecteur")
		}
		if err := changer(&n); err != nil {
			return err
		}
		if err := n.Valider(); err != nil {
			return err
		}
		brut, _ := json.Marshal(n)
		var champ map[string]any
		_ = json.Unmarshal(brut, &champ)
		col["netflow"] = champ
		doc["collecteur"] = col
		return nil
	}, q.qui(), q.t)
}
