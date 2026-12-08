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

// Leazone (DHCP) d'un collecteur dans l'interface (SPEC § 163) : carte de
// l'onglet « Collecte », sur le modèle du contrôleur UniFi. Le jeton d'API
// est chiffré avant d'être rangé (mêmes fonctions que les secrets UniFi),
// jamais réaffiché ; laissé vide à la modification, il est gardé (si
// l'adresse et l'empreinte n'ont pas changé). Enregistrement audité comme
// tout changement de configuration (ModifierConfigSi).
//
// Coût : 1 requête instantanée par affichage de la page du collecteur
// (état du relevé), passée par le cache de la console, et seulement si
// Leazone est réglé.

// vueLeazone : carte « Leazone (DHCP) ».
type vueLeazone struct {
	// Capable : le collecteur annonce la capacité « leazone » (un plus
	// ancien refuserait toute sa configuration avec la clé).
	Capable bool
	// Regle : réglage rangé, jeton vidé (jamais affiché).
	Regle      *config.Leazone
	Intervalle string // « 5 min » : intervalle réglé, à lire (vide : défaut)
	// IntervalleSaisie : le même, relu par le formulaire (« 5m »).
	IntervalleSaisie string
	Etat             cellule // pastille de la carte
	// EmpreinteCourte : empreinte épinglée, abrégée.
	EmpreinteCourte string
}

// leazoneDe : réglage et état (cfg : configuration effective, peut être nil).
func (c *Console) leazoneDe(ctx context.Context, col flotte.InfoMachine, cfg *config.Collecteur, t time.Time) vueLeazone {
	v := vueLeazone{Capable: flotte.ACapacite(col.Capacites, config.CapaciteLeazone)}
	if cfg == nil || cfg.Leazone == nil {
		return v
	}
	copie := *cfg.Leazone
	copie.Jeton = ""
	v.Regle = &copie
	if copie.Intervalle > 0 {
		v.Intervalle = dureeCourte(time.Duration(copie.Intervalle))
		v.IntervalleSaisie = dureeSaisie(time.Duration(copie.Intervalle))
	}
	if e := copie.Empreinte; len(e) > 12 {
		v.EmpreinteCourte = e[:8] + "…" + e[len(e)-4:]
	}
	// 35 min : un relevé toutes les 30 min au plus.
	up := c.parEtiquette(ctx, `last_over_time(up{job="leazone", instance=`+strconv.Quote(copie.Machine)+`}[35m])`, t, "instance")
	v.Etat = etatUp(up, copie.Machine, "relevé", "en échec")
	// Échec : raison envoyée par le collecteur (0.6.51), la plus récente.
	if v.Etat.Classe == "erreur" {
		motifs := c.parEtiquette(ctx, `max by (motif) (last_over_time(mirador_releve_erreur{job="leazone", instance=`+strconv.Quote(copie.Machine)+`}[35m]))`, t, "motif")
		v.Etat.Detail = texteMotif(motifs)
	}
	return v
}

// textesMotifs : phrase de chaque motif d'échec (liste fermée, envoyée par
// le collecteur ; voir leazone.Motif).
var textesMotifs = map[string]string{ // #nosec G101 -- phrases affichées (motifs d'échec), pas des secrets
	"injoignable":    "injoignable : pas de réponse (pare-feu, mauvaise adresse IP ou mauvais DNS)",
	"refuse":         "connexion refusée : rien n'écoute sur ce port",
	"dns":            "nom inconnu du DNS (vu depuis le collecteur)",
	"hors_lan":       "le nom mène à une adresse hors du LAN : refusé",
	"certificat_nom": "certificat fait pour un autre nom : mettre dans l'adresse le nom du certificat",
	"certificat":     "certificat non reconnu : s'il est fait maison, indiquer son empreinte",
	"empreinte":      "certificat différent de l'empreinte épinglée (renouvelé ?)",
	"jeton":          "jeton refusé : révoqué, expiré, ou second facteur exigé pour son compte",
	"droits":         "droits insuffisants : compte « readonly » au moins",
	"http":           "réponse HTTP inattendue (voir le journal du collecteur)",
	"reponse":        "réponse illisible ou trop grande",
	"secret":         "jeton non déchiffré : l'enregistrer à nouveau",
}

// texteMotif : phrase du motif le plus récent (valeur = heure de l'échec) ;
// collecteur ancien ou motif inconnu : renvoi au journal.
func texteMotif(motifs map[string]float64) string {
	dernier, quand := "", -1.0
	for m, v := range motifs {
		if v > quand {
			dernier, quand = m, v
		}
	}
	if s, ok := textesMotifs[dernier]; ok {
		return s
	}
	return "voir le journal du collecteur (journalctl -u mirador-collector)"
}

// postLeazone : enregistrer ou retirer le relevé Leazone (code 2FA ou mode
// administration, comme UniFi).
func (c *Console) postLeazone(q *req, m flotte.InfoMachine, action string) (string, error) {
	ctx := q.r.Context()
	portee := "machine:" + strconv.FormatInt(m.ID, 10)
	if action == "leazone_retirer" {
		err := flotte.ModifierConfigSi(ctx, c.db, portee, func(doc map[string]any) error {
			col := lireCollecteurPortee(doc)
			delete(col, "leazone")
			if len(col) == 0 {
				delete(doc, "collecteur")
			} else {
				doc["collecteur"] = col
			}
			return nil
		}, q.qui(), q.t)
		return "relevé Leazone arrêté", err
	}
	if !flotte.ACapacite(m.Capacites, config.CapaciteLeazone) {
		return "", errors.New("leazone : ce collecteur ne connaît pas encore Leazone : le mettre à jour d'abord")
	}
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	l := config.Leazone{Machine: f("machine"), Adresse: strings.TrimRight(f("adresse"), "/"),
		Empreinte: strings.ToLower(strings.ReplaceAll(f("empreinte"), ":", ""))}
	if v := f("intervalle"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return "", errors.New("intervalle : durée attendue (ex. 5m, 10m)")
		}
		l.Intervalle = config.Duree(d)
	}
	jeton := f("jeton")
	noms, err := nomsEquipements(ctx, c, m.ID)
	if err != nil {
		return "", err
	}
	err = flotte.ModifierConfigSi(ctx, c.db, portee, func(doc map[string]any) error {
		col := lireCollecteurPortee(doc)
		if jeton == "" {
			ancien, _ := col["leazone"].(map[string]any)
			if ancien == nil {
				return errors.New("leazone : jeton d'API obligatoire")
			}
			// Serveur ou empreinte changés : le jeton gardé ne part pas vers
			// une autre adresse (même règle que UniFi).
			a, _ := ancien["adresse"].(string)
			e, _ := ancien["empreinte"].(string)
			if a != l.Adresse || e != l.Empreinte {
				return errors.New("leazone : adresse ou empreinte changée : saisir de nouveau le jeton d'API")
			}
			l.Jeton, _ = ancien["jeton"].(string)
		} else {
			l.Jeton = jeton // forme contrôlée ci-dessous, avant le chiffrement
		}
		if err := verifierLeazone(col, l, noms); err != nil {
			return err
		}
		if jeton != "" {
			chiffre, err := flotte.ChiffrerSecretSNMP(c.opt.Cle, jeton)
			if err != nil {
				return err
			}
			l.Jeton = chiffre
		}
		brut, _ := json.Marshal(l)
		var champ map[string]any
		_ = json.Unmarshal(brut, &champ)
		col["leazone"] = champ
		doc["collecteur"] = col
		return nil
	}, q.qui(), q.t)
	return "Leazone enregistré : étendues et baux DHCP relevés par le collecteur à partir de maintenant", err
}

// verifierLeazone : le réglage passe les contrôles du collecteur
// (équipement rattaché, adresse du LAN, forme du jeton…), avec le reste de
// sa configuration. Les messages ne contiennent jamais le jeton.
func verifierLeazone(col map[string]any, l config.Leazone, equipements []string) error {
	copie := map[string]any{}
	for k, v := range col {
		copie[k] = v
	}
	copie["leazone"] = l
	copie["equipements"] = equipements
	brut, err := json.Marshal(copie)
	if err != nil {
		return err
	}
	var cc config.Collecteur
	if err := json.Unmarshal(brut, &cc); err != nil {
		return err
	}
	return cc.Valider()
}

// dureeSaisie : durée relue par time.ParseDuration, sans « 0s » inutile
// (« 5m » plutôt que « 5m0s » ; « 1m30s » reste tel quel).
func dureeSaisie(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") || strings.HasSuffix(s, "h0m0s") {
		s = strings.TrimSuffix(s, "0s")
		s = strings.TrimSuffix(s, "h0m")
		if !strings.HasSuffix(s, "m") && !strings.HasSuffix(s, "h") {
			s += "h"
		}
	}
	return s
}
