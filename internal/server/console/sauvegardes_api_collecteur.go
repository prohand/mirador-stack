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

// Serveurs de sauvegarde d'un collecteur dans l'interface (SPEC § 257) :
// carte de l'onglet « Collecte », une ligne par serveur Veeam Backup &
// Replication ou Commvault. Mêmes règles que les hôtes VMware
// (vsphere_collecteur.go) : mot de passe chiffré, jamais réaffiché, gardé
// seulement vers la même adresse et le même utilisateur ; empreinte
// épinglée relue côté serveur.
//
// Coût : 3 requêtes instantanées par affichage de la page du collecteur
// (4 en cas d'échec), seulement si des serveurs sont réglés.

const jobSauvAPI = "sauvegardes_api"

type vueSauvAPI struct {
	Capable bool
	Liste   []ligneSauvAPI
	Max     int
}

type ligneSauvAPI struct {
	Machine, Logiciel, NomLogiciel   string
	Adresse, Utilisateur             string
	Intervalle, IntervalleSaisie     string
	Empreinte, EmpreinteCourte       string
	EmpreinteVue, EmpreinteVueCourte string
	Version                          string
	Travaux                          int
	Etat                             cellule
}

// textesMotifsSauvAPI : phrases propres aux serveurs de sauvegarde.
var textesMotifsSauvAPI = map[string]string{ // #nosec G101 -- phrases affichées, pas des secrets
	"identifiants": "utilisateur ou mot de passe refusé par le serveur de sauvegarde",
	"droits":       "accès interdit : donner au compte un rôle de lecture (Veeam : « Backup Viewer » ; Commvault : « View »)",
	"reponse":      "réponse de l'API illisible ou trop grande",
	"empreinte":    "certificat du serveur différent de celui épinglé",
	"api":          "API introuvable : vérifier le port (Veeam : 9419) et la version (Veeam 12 ou plus)",
}

func texteMotifSauvAPI(motifs map[string]float64) string {
	dernier, quand := "", -1.0
	for m, v := range motifs {
		if v > quand {
			dernier, quand = m, v
		}
	}
	if s, ok := textesMotifsSauvAPI[dernier]; ok {
		return s
	}
	return texteMotif(map[string]float64{dernier: 0})
}

// cleSauvAPI : clé d'une ligne (équipement et logiciel).
func cleSauvAPI(machine, logiciel string) string { return machine + "\x00" + logiciel }

// sauvAPIDe : réglages et états (cfg : configuration effective, peut être nil).
func (c *Console) sauvAPIDe(ctx context.Context, col flotte.InfoMachine, cfg *config.Collecteur, t time.Time) vueSauvAPI {
	v := vueSauvAPI{Capable: flotte.ACapacite(col.Capacites, config.CapaciteSauvegardesAPI), Max: config.MaxSauvegardesAPI}
	if cfg == nil || len(cfg.SauvegardesAPI) == 0 {
		return v
	}
	var machines []string
	for _, s := range cfg.SauvegardesAPI {
		machines = append(machines, s.Machine)
	}
	sel := instancesRe(machines) + `, job="` + jobSauvAPI + `"`
	up := c.parEtiquette(ctx, `last_over_time(up{`+sel+`}[90m])`, t, "instance", "logiciel")
	vues := c.parEtiquette(ctx, `max by (instance, logiciel, empreinte) (last_over_time(mirador_sauvapi_certificat_info{`+sel+`}[90m]))`, t, "instance", "logiciel", "empreinte")
	versions := c.parEtiquette(ctx, `max by (instance, logiciel, version) (last_over_time(mirador_sauvapi_info{`+sel+`}[90m]))`, t, "instance", "logiciel", "version")
	nb := c.parEtiquette(ctx, `last_over_time(mirador_sauvapi_travaux{`+sel+`}[90m])`, t, "instance", "logiciel")
	var motifs map[string]float64
	for _, s := range cfg.SauvegardesAPI {
		k := cleSauvAPI(s.Machine, s.Logiciel)
		l := ligneSauvAPI{Machine: s.Machine, Logiciel: s.Logiciel, NomLogiciel: config.NomLogiciel(s.Logiciel),
			Adresse: s.Adresse, Utilisateur: s.Utilisateur, Empreinte: s.Empreinte, EmpreinteCourte: courte(s.Empreinte),
			Travaux: int(nb[k])}
		if s.Intervalle > 0 {
			l.Intervalle = dureeCourte(time.Duration(s.Intervalle))
			l.IntervalleSaisie = dureeSaisie(time.Duration(s.Intervalle))
		}
		if e := empreinteVue(vues, k); e != "" && e != s.Empreinte {
			l.EmpreinteVue, l.EmpreinteVueCourte = e, courte(e)
		}
		for x := range versions {
			if ver, ok := strings.CutPrefix(x, k+"\x00"); ok {
				l.Version = ver
			}
		}
		l.Etat = etatUp(up, k, "relevé", "en échec")
		if l.Etat.Classe == "erreur" {
			if motifs == nil {
				motifs = c.parEtiquette(ctx, `max by (instance, logiciel, motif) (last_over_time(mirador_releve_erreur{`+sel+`}[90m]))`, t, "instance", "logiciel", "motif")
			}
			lui := map[string]float64{}
			for x, val := range motifs {
				if m, ok := strings.CutPrefix(x, k+"\x00"); ok {
					lui[m] = val
				}
			}
			l.Etat.Detail = texteMotifSauvAPI(lui)
		}
		v.Liste = append(v.Liste, l)
	}
	return v
}

// postSauvAPI : ajouter, modifier, épingler ou retirer un serveur (code
// 2FA ou mode administration). Un serveur est repéré par son équipement et
// son logiciel.
func (c *Console) postSauvAPI(q *req, m flotte.InfoMachine, action string) (string, error) {
	ctx := q.r.Context()
	portee := "machine:" + strconv.FormatInt(m.ID, 10)
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	machine, logiciel := f("machine"), f("logiciel")
	if !config.LogicielConnu(logiciel) {
		return "", errors.New("logiciel inconnu (Veeam ou Commvault)")
	}
	ecrire := func(modifier func(liste []any, pos int) ([]any, error)) error {
		return flotte.ModifierConfigSi(ctx, c.db, portee, func(doc map[string]any) error {
			col := lireCollecteurPortee(doc)
			liste, _ := col[config.CapaciteSauvegardesAPI].([]any)
			pos := -1
			for i, x := range liste {
				if mx, _ := x.(map[string]any); mx != nil && mx["machine"] == machine && mx["logiciel"] == logiciel {
					pos = i
				}
			}
			nouvelle, err := modifier(liste, pos)
			if err != nil {
				return err
			}
			if len(nouvelle) == 0 {
				delete(col, config.CapaciteSauvegardesAPI)
			} else {
				col[config.CapaciteSauvegardesAPI] = nouvelle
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
	case "sauvapi_retirer":
		err := ecrire(func(liste []any, pos int) ([]any, error) {
			if pos < 0 {
				return nil, errors.New("serveur de sauvegarde introuvable")
			}
			return append(append([]any(nil), liste[:pos]...), liste[pos+1:]...), nil
		})
		return "serveur de sauvegarde retiré", err
	case "sauvapi_epingler":
		vues := c.parEtiquette(ctx, `max by (instance, logiciel, empreinte) (last_over_time(mirador_sauvapi_certificat_info{instance=`+
			strconv.Quote(machine)+`, logiciel=`+strconv.Quote(logiciel)+`, job="`+jobSauvAPI+`"}[90m]))`, q.t, "instance", "logiciel", "empreinte")
		e := empreinteVue(vues, cleSauvAPI(machine, logiciel))
		if e == "" {
			return "", errors.New("aucun certificat vu par le collecteur pour ce serveur (ou plusieurs) : attendre une lecture")
		}
		err := ecrire(func(liste []any, pos int) ([]any, error) {
			if pos < 0 {
				return nil, errors.New("serveur de sauvegarde introuvable")
			}
			nouvelle := append([]any(nil), liste...)
			mx, _ := nouvelle[pos].(map[string]any)
			copie := map[string]any{}
			for k, v := range mx {
				copie[k] = v
			}
			copie["empreinte"] = e
			nouvelle[pos] = copie
			return nouvelle, nil
		})
		return "certificat épinglé : seul celui-ci sera accepté", err
	}
	if !flotte.ACapacite(m.Capacites, config.CapaciteSauvegardesAPI) {
		return "", errors.New("serveurs de sauvegarde : ce collecteur ne les connaît pas encore : le mettre à jour d'abord")
	}
	s := config.SauvegardeAPI{Machine: machine, Logiciel: logiciel, Adresse: f("adresse"), Utilisateur: f("utilisateur"),
		Empreinte: strings.ToLower(strings.ReplaceAll(f("empreinte"), ":", ""))}
	if s.Adresse != "" && !strings.Contains(s.Adresse, "://") {
		// « 192.168.1.40 » suffit : port habituel de l'API ajouté pour Veeam.
		s.Adresse = "https://" + s.Adresse
		if logiciel == config.LogicielVeeam && !strings.Contains(strings.TrimPrefix(s.Adresse, "https://"), ":") {
			s.Adresse += ":9419"
		}
	}
	if v := f("intervalle"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return "", errors.New("intervalle : durée attendue (ex. 5m, 15m)")
		}
		s.Intervalle = config.Duree(d)
	}
	mdp := q.r.PostFormValue("mot_de_passe") // espaces gardés : ils comptent
	noms, err := nomsEquipements(ctx, c, m.ID)
	if err != nil {
		return "", err
	}
	err = ecrire(func(liste []any, pos int) ([]any, error) {
		switch {
		case mdp != "":
			s.MotDePasse = mdp
		case pos >= 0:
			ancien, _ := liste[pos].(map[string]any)
			a, _ := ancien["adresse"].(string)
			u, _ := ancien["utilisateur"].(string)
			em, _ := ancien["empreinte"].(string)
			if a != s.Adresse || u != s.Utilisateur || (em != "" && em != s.Empreinte) {
				return nil, errors.New("serveurs de sauvegarde : adresse, utilisateur ou empreinte changé : saisir de nouveau le mot de passe")
			}
			s.MotDePasse, _ = ancien["mot_de_passe"].(string)
		default:
			return nil, errors.New("serveurs de sauvegarde : mot de passe demandé")
		}
		var champ map[string]any
		brut, _ := json.Marshal(s)
		_ = json.Unmarshal(brut, &champ)
		nouvelle := append([]any(nil), liste...)
		if pos >= 0 {
			nouvelle[pos] = champ
		} else {
			nouvelle = append(nouvelle, champ)
		}
		if err := verifierCollecteur(map[string]any{}, config.CapaciteSauvegardesAPI, nouvelle, noms); err != nil {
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
	return "serveur de sauvegarde enregistré : lu par le collecteur à partir de maintenant", err
}
