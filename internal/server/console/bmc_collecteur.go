// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/server/flotte"
)

// Cartes de gestion d'un collecteur dans l'interface (SPEC § 199) : carte
// de l'onglet « Collecte », une ligne par carte (équipement, protocole,
// adresse, état). Mot de passe chiffré avant d'être rangé, jamais
// réaffiché ; laissé vide à la modification, il est gardé seulement vers
// la même adresse, le même protocole, le même utilisateur et sans
// retirer ni changer l'empreinte épinglée (épingler est toujours permis).
//
// « Épingler » : l'empreinte du certificat vu par le collecteur
// (mirador_bmc_certificat_info) est relue côté serveur, jamais prise du
// formulaire.
//
// Coût : 2 requêtes instantanées par affichage de la page du collecteur
// (3 en cas d'échec), seulement si des cartes sont réglées.

type vueBmc struct {
	Capable bool
	Liste   []ligneBmc
	Max     int
}

type ligneBmc struct {
	Machine, Protocole, Adresse, Utilisateur string
	Intervalle, IntervalleSaisie             string
	Empreinte, EmpreinteCourte               string
	EmpreinteVue, EmpreinteVueCourte         string // certificat vu, différent de l'épinglé
	Etat                                     cellule
}

// textesMotifsBmc : phrases propres aux cartes de gestion.
var textesMotifsBmc = map[string]string{ // #nosec G101 -- phrases affichées, pas des secrets
	"identifiants": "utilisateur ou mot de passe refusé par la carte",
	"droits":       "accès interdit : donner au compte le rôle « lecture seule » (ReadOnly / Operator)",
	"reponse":      "réponse Redfish illisible ou trop grande",
	"ipmi":         "erreur IPMI (IPMI sur le réseau désactivé sur la carte ?)",
	"empreinte":    "certificat de la carte différent de celui retenu",
}

func texteMotifBmc(motifs map[string]float64) string {
	dernier, quand := "", -1.0
	for m, v := range motifs {
		if v > quand {
			dernier, quand = m, v
		}
	}
	if s, ok := textesMotifsBmc[dernier]; ok {
		return s
	}
	return texteMotif(map[string]float64{dernier: 0})
}

func courte(x string) string {
	if len(x) > 12 {
		return x[:8] + "…" + x[len(x)-4:]
	}
	return x
}

// bmcDe : réglages et états (cfg : configuration effective, peut être nil).
func (c *Console) bmcDe(ctx context.Context, col flotte.InfoMachine, cfg *config.Collecteur, t time.Time) vueBmc {
	v := vueBmc{Capable: flotte.ACapacite(col.Capacites, config.CapaciteBmc), Max: config.MaxBmc}
	if cfg == nil || len(cfg.Bmc) == 0 {
		return v
	}
	var machines []string
	for _, b := range cfg.Bmc {
		machines = append(machines, b.Machine)
	}
	sel := instancesRe(machines) + `, job="bmc"`
	up := c.parEtiquette(ctx, `last_over_time(up{`+sel+`}[20m])`, t, "instance")
	vues := c.parEtiquette(ctx, `max by (instance, empreinte) (last_over_time(mirador_bmc_certificat_info{`+sel+`}[20m]))`, t, "instance", "empreinte")
	var motifs map[string]float64
	for _, b := range cfg.Bmc {
		l := ligneBmc{Machine: b.Machine, Protocole: b.Protocole, Adresse: b.Adresse, Utilisateur: b.Utilisateur,
			Empreinte: b.Empreinte, EmpreinteCourte: courte(b.Empreinte)}
		if b.Intervalle > 0 {
			l.Intervalle = dureeCourte(time.Duration(b.Intervalle))
			l.IntervalleSaisie = dureeSaisie(time.Duration(b.Intervalle))
		}
		if e := empreinteVue(vues, b.Machine); e != "" && e != b.Empreinte {
			l.EmpreinteVue, l.EmpreinteVueCourte = e, courte(e)
		}
		l.Etat = etatUp(up, b.Machine, "relevée", "en échec")
		if l.Etat.Classe == "erreur" {
			if motifs == nil {
				motifs = c.parEtiquette(ctx, `max by (instance, motif) (last_over_time(mirador_releve_erreur{`+sel+`}[20m]))`, t, "instance", "motif")
			}
			lui := map[string]float64{}
			for k, x := range motifs {
				if m, ok := strings.CutPrefix(k, b.Machine+"\x00"); ok {
					lui[m] = x
				}
			}
			l.Etat.Detail = texteMotifBmc(lui)
		}
		v.Liste = append(v.Liste, l)
	}
	return v
}

// empreinteVue : seule empreinte vue pour la carte (vide si aucune ou
// plusieurs : on n'épingle pas au hasard).
func empreinteVue(vues map[string]float64, machine string) string {
	trouvee := ""
	for k := range vues {
		if e, ok := strings.CutPrefix(k, machine+"\x00"); ok {
			if trouvee != "" {
				return ""
			}
			trouvee = e
		}
	}
	return trouvee
}

// postBmc : ajouter, modifier, épingler ou retirer une carte (code 2FA ou
// mode administration). Une carte est repérée par son équipement.
func (c *Console) postBmc(q *req, m flotte.InfoMachine, action string) (string, error) {
	ctx := q.r.Context()
	portee := "machine:" + strconv.FormatInt(m.ID, 10)
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	machine := f("machine")
	ecrire := func(modifier func(liste []any, pos int) ([]any, error)) error {
		return flotte.ModifierConfigSi(ctx, c.db, portee, func(doc map[string]any) error {
			col := lireCollecteurPortee(doc)
			liste, _ := col[config.CapaciteBmc].([]any)
			pos := -1
			for i, x := range liste {
				if mx, _ := x.(map[string]any); mx != nil && mx["machine"] == machine {
					pos = i
				}
			}
			nouvelle, err := modifier(liste, pos)
			if err != nil {
				return err
			}
			if len(nouvelle) == 0 {
				delete(col, config.CapaciteBmc)
			} else {
				col[config.CapaciteBmc] = nouvelle
			}
			if len(col) == 0 {
				delete(doc, "collecteur")
			} else {
				doc["collecteur"] = col
			}
			return nil
		}, q.qui(), q.t)
	}
	switch action {
	case "bmc_retirer":
		err := ecrire(func(liste []any, pos int) ([]any, error) {
			if pos < 0 {
				return nil, errors.New("carte de gestion introuvable")
			}
			return append(append([]any(nil), liste[:pos]...), liste[pos+1:]...), nil
		})
		return "carte de gestion retirée", err
	case "bmc_epingler":
		vues := c.parEtiquette(ctx, `max by (instance, empreinte) (last_over_time(mirador_bmc_certificat_info{instance=`+
			strconv.Quote(machine)+`, job="bmc"}[20m]))`, q.t, "instance", "empreinte")
		e := empreinteVue(vues, machine)
		if e == "" {
			return "", errors.New("aucun certificat vu par le collecteur pour cette carte (ou plusieurs) : attendre une lecture")
		}
		err := ecrire(func(liste []any, pos int) ([]any, error) {
			if pos < 0 {
				return nil, errors.New("carte de gestion introuvable")
			}
			nouvelle := append([]any(nil), liste...)
			mx, _ := nouvelle[pos].(map[string]any)
			if mx["protocole"] != config.ProtocoleRedfish {
				return nil, errors.New("certificat à retenir : en Redfish seulement")
			}
			copie := map[string]any{}
			for k, v := range mx {
				copie[k] = v
			}
			copie["empreinte"] = e
			nouvelle[pos] = copie
			return nouvelle, nil
		})
		return "certificat retenu : seul celui-ci sera accepté", err
	}
	if !flotte.ACapacite(m.Capacites, config.CapaciteBmc) {
		return "", errors.New("cartes de gestion : ce collecteur ne les connaît pas encore : le mettre à jour d'abord")
	}
	b := config.Bmc{Machine: machine, Protocole: f("protocole"), Adresse: f("adresse"), Utilisateur: f("utilisateur"),
		Empreinte: strings.ToLower(strings.ReplaceAll(f("empreinte"), ":", ""))}
	if b.Protocole == config.ProtocoleRedfish && b.Adresse != "" && !strings.Contains(b.Adresse, "://") {
		b.Adresse = "https://" + b.Adresse // « 192.168.1.50 » suffit
	}
	if v := f("intervalle"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return "", errors.New("intervalle : durée attendue (ex. 2m, 5m)")
		}
		b.Intervalle = config.Duree(d)
	}
	mdp := q.r.PostFormValue("mot_de_passe") // espaces gardés : ils comptent
	noms, err := nomsEquipements(ctx, c, m.ID)
	if err != nil {
		return "", err
	}
	err = ecrire(func(liste []any, pos int) ([]any, error) {
		switch {
		case mdp != "":
			b.MotDePasse = mdp
		case pos >= 0:
			ancien, _ := liste[pos].(map[string]any)
			a, _ := ancien["adresse"].(string)
			p, _ := ancien["protocole"].(string)
			u, _ := ancien["utilisateur"].(string)
			em, _ := ancien["empreinte"].(string)
			if a != b.Adresse || p != b.Protocole || u != b.Utilisateur || (em != "" && em != b.Empreinte) {
				return nil, errors.New("cartes de gestion : adresse, protocole, utilisateur ou empreinte changé : saisir de nouveau le mot de passe")
			}
			b.MotDePasse, _ = ancien["mot_de_passe"].(string)
		default:
			return nil, errors.New("cartes de gestion : mot de passe demandé")
		}
		var champ map[string]any
		brut, _ := json.Marshal(b)
		_ = json.Unmarshal(brut, &champ)
		nouvelle := append([]any(nil), liste...)
		if pos >= 0 {
			nouvelle[pos] = champ
		} else {
			nouvelle = append(nouvelle, champ)
		}
		if err := verifierCollecteur(map[string]any{}, config.CapaciteBmc, nouvelle, noms); err != nil {
			return nil, err
		}
		if mdp != "" {
			chiffre, err := flotte.ChiffrerSecretSNMP(c.opt.Cle, mdp)
			if err != nil {
				return nil, err
			}
			champ["mot_de_passe"] = chiffre
		}
		return nouvelle, nil
	})
	return "carte de gestion enregistrée : lue par le collecteur à partir de maintenant", err
}
