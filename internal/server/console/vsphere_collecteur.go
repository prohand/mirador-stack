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

// Hôtes VMware d'un collecteur dans l'interface (SPEC § 214.8) : carte de
// l'onglet « Collecte », une ligne par hôte ESXi (ou vCenter). Mêmes
// règles que les cartes de gestion (bmc_collecteur.go) : mot de passe
// chiffré, jamais réaffiché, gardé seulement vers la même adresse et le
// même utilisateur ; empreinte épinglée relue côté serveur.
//
// Coût : 2 requêtes instantanées par affichage de la page du collecteur
// (3 en cas d'échec), seulement si des hôtes sont réglés.

type vueVSphere struct {
	Capable bool
	Liste   []ligneVSphere
	Max     int
}

type ligneVSphere struct {
	Machine, Adresse, Utilisateur    string
	Intervalle, IntervalleSaisie     string
	Empreinte, EmpreinteCourte       string
	EmpreinteVue, EmpreinteVueCourte string
	Produit                          string // « VMware ESXi 8.0.2… » (dernière lecture)
	VMs                              int
	Etat                             cellule
}

// textesMotifsVSphere : phrases propres à vSphere.
var textesMotifsVSphere = map[string]string{ // #nosec G101 -- phrases affichées, pas des secrets
	"identifiants": "utilisateur ou mot de passe refusé par l'hôte",
	"droits":       "accès interdit : donner au compte le rôle « Lecture seule » (Read-only) à la racine de l'hôte",
	"reponse":      "réponse vSphere illisible ou trop grande",
	"empreinte":    "certificat de l'hôte différent de celui épinglé",
}

func texteMotifVSphere(motifs map[string]float64) string {
	dernier, quand := "", -1.0
	for m, v := range motifs {
		if v > quand {
			dernier, quand = m, v
		}
	}
	if s, ok := textesMotifsVSphere[dernier]; ok {
		return s
	}
	return texteMotif(map[string]float64{dernier: 0})
}

// vsphereDe : réglages et états (cfg : configuration effective, peut être nil).
func (c *Console) vsphereDe(ctx context.Context, col flotte.InfoMachine, cfg *config.Collecteur, t time.Time) vueVSphere {
	v := vueVSphere{Capable: flotte.ACapacite(col.Capacites, config.CapaciteVSphere), Max: config.MaxVSphere}
	if cfg == nil || len(cfg.VSphere) == 0 {
		return v
	}
	var machines []string
	for _, h := range cfg.VSphere {
		machines = append(machines, h.Machine)
	}
	sel := instancesRe(machines) + `, job="vsphere"`
	up := c.parEtiquette(ctx, `last_over_time(up{`+sel+`}[20m])`, t, "instance")
	vues := c.parEtiquette(ctx, `max by (instance, empreinte) (last_over_time(mirador_vsphere_certificat_info{`+sel+`}[20m]))`, t, "instance", "empreinte")
	produits := c.parEtiquette(ctx, `max by (instance, produit) (last_over_time(mirador_vsphere_info{`+sel+`}[20m]))`, t, "instance", "produit")
	nbVM := c.parEtiquette(ctx, `count by (instance) (last_over_time(mirador_invite_info{`+sel+`}[20m]))`, t, "instance")
	var motifs map[string]float64
	for _, h := range cfg.VSphere {
		l := ligneVSphere{Machine: h.Machine, Adresse: h.Adresse, Utilisateur: h.Utilisateur,
			Empreinte: h.Empreinte, EmpreinteCourte: courte(h.Empreinte), VMs: int(nbVM[h.Machine])}
		if h.Intervalle > 0 {
			l.Intervalle = dureeCourte(time.Duration(h.Intervalle))
			l.IntervalleSaisie = dureeSaisie(time.Duration(h.Intervalle))
		}
		if e := empreinteVue(vues, h.Machine); e != "" && e != h.Empreinte {
			l.EmpreinteVue, l.EmpreinteVueCourte = e, courte(e)
		}
		for k := range produits {
			if p, ok := strings.CutPrefix(k, h.Machine+"\x00"); ok {
				l.Produit = p
			}
		}
		l.Etat = etatUp(up, h.Machine, "relevé", "en échec")
		if l.Etat.Classe == "erreur" {
			if motifs == nil {
				motifs = c.parEtiquette(ctx, `max by (instance, motif) (last_over_time(mirador_releve_erreur{`+sel+`}[20m]))`, t, "instance", "motif")
			}
			lui := map[string]float64{}
			for k, x := range motifs {
				if m, ok := strings.CutPrefix(k, h.Machine+"\x00"); ok {
					lui[m] = x
				}
			}
			l.Etat.Detail = texteMotifVSphere(lui)
		}
		v.Liste = append(v.Liste, l)
	}
	return v
}

// postVSphere : ajouter, modifier, épingler ou retirer un hôte (code 2FA
// ou mode administration). Un hôte est repéré par son équipement.
func (c *Console) postVSphere(q *req, m flotte.InfoMachine, action string) (string, error) {
	ctx := q.r.Context()
	portee := "machine:" + strconv.FormatInt(m.ID, 10)
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	machine := f("machine")
	ecrire := func(modifier func(liste []any, pos int) ([]any, error)) error {
		return flotte.ModifierConfigSi(ctx, c.db, portee, func(doc map[string]any) error {
			col := lireCollecteurPortee(doc)
			liste, _ := col[config.CapaciteVSphere].([]any)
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
				delete(col, config.CapaciteVSphere)
			} else {
				col[config.CapaciteVSphere] = nouvelle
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
	case "vsphere_retirer":
		err := ecrire(func(liste []any, pos int) ([]any, error) {
			if pos < 0 {
				return nil, errors.New("hôte VMware introuvable")
			}
			return append(append([]any(nil), liste[:pos]...), liste[pos+1:]...), nil
		})
		return "hôte VMware retiré", err
	case "vsphere_epingler":
		vues := c.parEtiquette(ctx, `max by (instance, empreinte) (last_over_time(mirador_vsphere_certificat_info{instance=`+
			strconv.Quote(machine)+`, job="vsphere"}[20m]))`, q.t, "instance", "empreinte")
		e := empreinteVue(vues, machine)
		if e == "" {
			return "", errors.New("aucun certificat vu par le collecteur pour cet hôte (ou plusieurs) : attendre une lecture")
		}
		err := ecrire(func(liste []any, pos int) ([]any, error) {
			if pos < 0 {
				return nil, errors.New("hôte VMware introuvable")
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
	if !flotte.ACapacite(m.Capacites, config.CapaciteVSphere) {
		return "", errors.New("hôtes VMware : ce collecteur ne les connaît pas encore : le mettre à jour d'abord")
	}
	h := config.VSphere{Machine: machine, Adresse: f("adresse"), Utilisateur: f("utilisateur"),
		Empreinte: strings.ToLower(strings.ReplaceAll(f("empreinte"), ":", ""))}
	if h.Adresse != "" && !strings.Contains(h.Adresse, "://") {
		h.Adresse = "https://" + h.Adresse // « 192.168.1.30 » suffit
	}
	if v := f("intervalle"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return "", errors.New("intervalle : durée attendue (ex. 2m, 5m)")
		}
		h.Intervalle = config.Duree(d)
	}
	mdp := q.r.PostFormValue("mot_de_passe") // espaces gardés : ils comptent
	noms, err := nomsEquipements(ctx, c, m.ID)
	if err != nil {
		return "", err
	}
	err = ecrire(func(liste []any, pos int) ([]any, error) {
		switch {
		case mdp != "":
			h.MotDePasse = mdp
		case pos >= 0:
			ancien, _ := liste[pos].(map[string]any)
			a, _ := ancien["adresse"].(string)
			u, _ := ancien["utilisateur"].(string)
			em, _ := ancien["empreinte"].(string)
			if a != h.Adresse || u != h.Utilisateur || (em != "" && em != h.Empreinte) {
				return nil, errors.New("hôtes VMware : adresse, utilisateur ou empreinte changé : saisir de nouveau le mot de passe")
			}
			h.MotDePasse, _ = ancien["mot_de_passe"].(string)
		default:
			return nil, errors.New("hôtes VMware : mot de passe demandé")
		}
		var champ map[string]any
		brut, _ := json.Marshal(h)
		_ = json.Unmarshal(brut, &champ)
		nouvelle := append([]any(nil), liste...)
		if pos >= 0 {
			nouvelle[pos] = champ
		} else {
			nouvelle = append(nouvelle, champ)
		}
		if err := verifierCollecteur(map[string]any{}, config.CapaciteVSphere, nouvelle, noms); err != nil {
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
	return "hôte VMware enregistré : lu par le collecteur à partir de maintenant", err
}
