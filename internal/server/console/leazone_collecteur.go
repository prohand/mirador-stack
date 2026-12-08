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
	// SecoursCapable : le collecteur connaît les serveurs de secours
	// (SPEC § 164) ; sinon le champ n'est pas proposé.
	SecoursCapable bool
	// SecoursSaisie : serveurs de secours, un par ligne (« adresse
	// [empreinte] »), relus par le formulaire.
	SecoursSaisie string
	// LuSur : dernier relevé fait sur un serveur de secours (adresse) ;
	// vide s'il a été fait sur le principal. CausePrincipal : pourquoi le
	// principal n'a pas répondu.
	LuSur, CausePrincipal string
}

// leazoneDe : réglage et état (cfg : configuration effective, peut être nil).
func (c *Console) leazoneDe(ctx context.Context, col flotte.InfoMachine, cfg *config.Collecteur, t time.Time) vueLeazone {
	v := vueLeazone{Capable: flotte.ACapacite(col.Capacites, config.CapaciteLeazone),
		SecoursCapable: flotte.ACapacite(col.Capacites, config.CapaciteLeazoneSecours)}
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
	var lignes []string
	for _, x := range copie.Secours {
		lignes = append(lignes, strings.TrimSpace(x.Adresse+" "+x.Empreinte))
	}
	v.SecoursSaisie = strings.Join(lignes, "\n")
	// Échec : raison envoyée par le collecteur (0.6.51), la plus récente.
	motifs := func() map[string]float64 {
		return c.parEtiquette(ctx, `max by (motif) (last_over_time(mirador_releve_erreur{job="leazone", instance=`+strconv.Quote(copie.Machine)+`}[35m]))`, t, "motif")
	}
	switch v.Etat.Classe {
	case "erreur":
		v.Etat.Detail = texteMotif(motifs())
	case "ok":
		// Cluster (SPEC § 164) : relevé fait sur un secours ? (série du
		// collecteur 0.6.52 et plus ; seulement si des secours sont réglés).
		if len(copie.Secours) == 0 {
			break
		}
		rang := c.parEtiquette(ctx, `last_over_time(mirador_leazone_serveur{job="leazone", instance=`+strconv.Quote(copie.Machine)+`}[35m])`, t, "instance")
		if r := int(rang[copie.Machine]); r >= 1 && r <= len(copie.Secours) {
			v.Etat = cellule{Classe: "attention", Texte: "lu sur un secours"}
			v.LuSur, v.CausePrincipal = copie.Secours[r-1].Adresse, texteMotif(motifs())
		}
	}
	return v
}

// lireSecours : serveurs de secours saisis, un par ligne : « adresse » ou
// « adresse empreinte » (empreinte avec ou sans « : », en minuscules).
// Les contrôles (https, LAN, doublons, nombre) sont ceux du collecteur.
func lireSecours(texte string) ([]config.LeazoneSecours, error) {
	var out []config.LeazoneSecours
	for _, ligne := range strings.Split(texte, "\n") {
		champs := strings.Fields(ligne)
		switch len(champs) {
		case 0:
			continue
		case 1, 2:
		default:
			return nil, errors.New("leazone : serveur de secours : « adresse » ou « adresse empreinte » par ligne")
		}
		s := config.LeazoneSecours{Adresse: strings.TrimRight(champs[0], "/")}
		if len(champs) == 2 {
			s.Empreinte = strings.ToLower(strings.ReplaceAll(champs[1], ":", ""))
		}
		out = append(out, s)
	}
	return out, nil
}

// memesSecours : même liste (adresses et empreintes, dans l'ordre) que
// celle rangée (« secours » du réglage en base, lu en JSON générique).
func memesSecours(ancien any, nouveaux []config.LeazoneSecours) bool {
	liste, _ := ancien.([]any)
	if len(liste) != len(nouveaux) {
		return false
	}
	for i, x := range liste {
		m, _ := x.(map[string]any)
		a, _ := m["adresse"].(string)
		e, _ := m["empreinte"].(string)
		if a != nouveaux[i].Adresse || e != nouveaux[i].Empreinte {
			return false
		}
	}
	return true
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
	// Serveurs de secours (SPEC § 164) : seulement si le collecteur les
	// connaît (un plus ancien les ignorerait : le serveur les lui retire).
	if texte := f("secours"); texte != "" {
		if !flotte.ACapacite(m.Capacites, config.CapaciteLeazoneSecours) {
			return "", errors.New("leazone : ce collecteur ne connaît pas encore les serveurs de secours : le mettre à jour d'abord")
		}
		sec, err := lireSecours(texte)
		if err != nil {
			return "", err
		}
		l.Secours = sec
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
			// Serveur ou empreinte changés (principal ou secours) : le jeton
			// gardé ne part pas vers une autre adresse (même règle que UniFi).
			a, _ := ancien["adresse"].(string)
			e, _ := ancien["empreinte"].(string)
			if a != l.Adresse || e != l.Empreinte || !memesSecours(ancien["secours"], l.Secours) {
				return errors.New("leazone : adresse, empreinte ou serveurs de secours changés : saisir de nouveau le jeton d'API")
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
