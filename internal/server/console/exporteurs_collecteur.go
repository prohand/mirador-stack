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

// Exporteurs Prometheus d'un collecteur dans l'interface (SPEC § 178) :
// carte de l'onglet « Collecte », une ligne par exporteur (équipement,
// nom, adresse, état). Jeton facultatif chiffré avant d'être rangé (mêmes
// fonctions que Leazone), jamais réaffiché ; laissé vide à la
// modification, il est gardé si l'adresse et l'empreinte n'ont pas changé.
//
// Coût : 3 requêtes instantanées par affichage de la page du collecteur,
// et seulement si des exporteurs sont réglés.

// vueExporteurs : carte « Exporteurs Prometheus ».
type vueExporteurs struct {
	// Capable : le collecteur annonce la capacité « prom ».
	Capable bool
	Liste   []ligneExporteur
	Max     int // nombre maximal d'exporteurs par collecteur
}

// ligneExporteur : un exporteur réglé (jeton jamais repris).
type ligneExporteur struct {
	Machine, Nom, Adresse string
	Intervalle            string // « 1 min » (vide : défaut)
	IntervalleSaisie      string // « 1m », relu par le formulaire
	Garder                string
	Empreinte             string
	EmpreinteCourte       string
	AJeton                bool
	Etat                  cellule
	// Series : séries gardées au dernier relevé ; Coupees : séries
	// laissées de côté (plafond ou trop d'étiquettes).
	Series, Coupees int
}

// textesMotifsExporteur : phrases propres aux exporteurs ; les autres
// motifs sont ceux de Leazone (textesMotifs).
var textesMotifsExporteur = map[string]string{ // #nosec G101 -- phrases affichées, pas des secrets
	"jeton":   "jeton refusé par l'exporteur (401)",
	"droits":  "accès interdit par l'exporteur (403)",
	"reponse": "page de métriques illisible ou trop grande (8 Mio au plus)",
}

// texteMotifExporteur : phrase du motif le plus récent.
func texteMotifExporteur(motifs map[string]float64) string {
	dernier, quand := "", -1.0
	for m, v := range motifs {
		if v > quand {
			dernier, quand = m, v
		}
	}
	if s, ok := textesMotifsExporteur[dernier]; ok {
		return s
	}
	return texteMotif(map[string]float64{dernier: 0})
}

// exporteursDe : réglages et états (cfg : configuration effective, peut être nil).
func (c *Console) exporteursDe(ctx context.Context, col flotte.InfoMachine, cfg *config.Collecteur, t time.Time) vueExporteurs {
	v := vueExporteurs{Capable: flotte.ACapacite(col.Capacites, config.CapaciteExporteurs), Max: config.MaxExporteurs}
	if cfg == nil || len(cfg.Exporteurs) == 0 {
		return v
	}
	var machines, jobs []string
	for _, e := range cfg.Exporteurs {
		machines, jobs = append(machines, e.Machine), append(jobs, e.Nom)
	}
	// Noms d'exporteurs : [a-z0-9_-] (contrôlés), sans caractère spécial
	// d'une expression régulière.
	sel := instancesRe(machines) + `, job=~` + strconv.Quote(strings.Join(jobs, "|"))
	// 15 min : un relevé toutes les 10 min au plus.
	up := c.parEtiquette(ctx, `last_over_time(up{`+sel+`}[15m])`, t, "instance", "job")
	series := c.parEtiquette(ctx, `last_over_time(mirador_exporteur_series{`+sel+`}[15m])`, t, "instance", "job")
	coupees := c.parEtiquette(ctx, `last_over_time(mirador_exporteur_series_coupees{`+sel+`}[15m])`, t, "instance", "job")
	var motifs map[string]float64 // lu seulement en cas d'échec
	for _, e := range cfg.Exporteurs {
		cle := e.Machine + "\x00" + e.Nom
		l := ligneExporteur{Machine: e.Machine, Nom: e.Nom, Adresse: e.Adresse, Garder: e.Garder,
			Empreinte: e.Empreinte, AJeton: e.Jeton != "",
			Series: int(series[cle]), Coupees: int(coupees[cle])}
		if e.Intervalle > 0 {
			l.Intervalle = dureeCourte(time.Duration(e.Intervalle))
			l.IntervalleSaisie = dureeSaisie(time.Duration(e.Intervalle))
		}
		if x := e.Empreinte; len(x) > 12 {
			l.EmpreinteCourte = x[:8] + "…" + x[len(x)-4:]
		}
		l.Etat = etatUp(up, cle, "relevé", "en échec")
		switch {
		case l.Etat.Classe == "erreur":
			if motifs == nil {
				motifs = c.parEtiquette(ctx, `max by (instance, job, motif) (last_over_time(mirador_releve_erreur{`+sel+`}[15m]))`,
					t, "instance", "job", "motif")
			}
			lui := map[string]float64{}
			for k, x := range motifs {
				if m, ok := strings.CutPrefix(k, cle+"\x00"); ok {
					lui[m] = x
				}
			}
			l.Etat.Detail = texteMotifExporteur(lui)
		case l.Etat.Classe == "ok" && l.Coupees > 0:
			l.Etat = cellule{Classe: "attention", Texte: "séries coupées",
				Detail: "trop de séries (2000 au plus) ou trop d'étiquettes (8 au plus) : filtrer avec « Garder »"}
		}
		v.Liste = append(v.Liste, l)
	}
	return v
}

// postExporteur : ajouter, modifier ou retirer un exporteur (code 2FA ou
// mode administration, comme Leazone). Un exporteur est repéré par
// (équipement, nom) : le même couple modifie la ligne existante.
func (c *Console) postExporteur(q *req, m flotte.InfoMachine, action string) (string, error) {
	ctx := q.r.Context()
	portee := "machine:" + strconv.FormatInt(m.ID, 10)
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	machine, nom := f("machine"), f("nom")
	if action == "prom_retirer" {
		err := flotte.ModifierConfigSi(ctx, c.db, portee, func(doc map[string]any) error {
			col := lireCollecteurPortee(doc)
			liste, _ := col[config.CapaciteExporteurs].([]any)
			garde := make([]any, 0, len(liste))
			for _, x := range liste {
				if !memeExporteur(x, machine, nom) {
					garde = append(garde, x)
				}
			}
			if len(garde) == 0 {
				delete(col, config.CapaciteExporteurs)
			} else {
				col[config.CapaciteExporteurs] = garde
			}
			if len(col) == 0 {
				delete(doc, "collecteur")
			} else {
				doc["collecteur"] = col
			}
			return nil
		}, q.qui(), q.t)
		return "exporteur retiré", err
	}
	if !flotte.ACapacite(m.Capacites, config.CapaciteExporteurs) {
		return "", errors.New("exporteurs : ce collecteur ne les connaît pas encore : le mettre à jour d'abord")
	}
	e := config.Exporteur{Machine: machine, Nom: strings.ToLower(nom), Adresse: f("adresse"), Garder: f("garder"),
		Empreinte: strings.ToLower(strings.ReplaceAll(f("empreinte"), ":", ""))}
	if v := f("intervalle"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return "", errors.New("intervalle : durée attendue (ex. 30s, 1m, 5m)")
		}
		e.Intervalle = config.Duree(d)
	}
	jeton := f("jeton")
	sansJeton := q.r.PostFormValue("sans_jeton") == "1"
	noms, err := nomsEquipements(ctx, c, m.ID)
	if err != nil {
		return "", err
	}
	err = flotte.ModifierConfigSi(ctx, c.db, portee, func(doc map[string]any) error {
		col := lireCollecteurPortee(doc)
		liste, _ := col[config.CapaciteExporteurs].([]any)
		pos := -1
		for i, x := range liste {
			if memeExporteur(x, e.Machine, e.Nom) {
				pos = i
			}
		}
		switch {
		case jeton != "":
			e.Jeton = jeton // forme contrôlée ci-dessous, avant le chiffrement
		case pos >= 0 && !sansJeton:
			// Jeton gardé seulement vers la même adresse et la même empreinte.
			ancien, _ := liste[pos].(map[string]any)
			if j, _ := ancien["jeton"].(string); j != "" {
				a, _ := ancien["adresse"].(string)
				em, _ := ancien["empreinte"].(string)
				if a != e.Adresse || em != e.Empreinte {
					return errors.New("exporteurs : adresse ou empreinte changée : saisir de nouveau le jeton (ou cocher « sans jeton »)")
				}
				e.Jeton = j
			}
		}
		var champ map[string]any
		brut, _ := json.Marshal(e)
		_ = json.Unmarshal(brut, &champ)
		nouvelle := append([]any(nil), liste...)
		if pos >= 0 {
			nouvelle[pos] = champ
		} else {
			nouvelle = append(nouvelle, champ)
		}
		if err := verifierCollecteur(col, config.CapaciteExporteurs, nouvelle, noms); err != nil {
			return err
		}
		if jeton != "" {
			chiffre, err := flotte.ChiffrerSecretSNMP(c.opt.Cle, jeton)
			if err != nil {
				return err
			}
			champ["jeton"] = chiffre
		}
		col[config.CapaciteExporteurs] = nouvelle
		doc["collecteur"] = col
		return nil
	}, q.qui(), q.t)
	return "exporteur enregistré : lu par le collecteur à partir de maintenant", err
}

// memeExporteur : la ligne rangée (JSON générique) est-elle l'exporteur
// (équipement, nom) ?
func memeExporteur(x any, machine, nom string) bool {
	m, _ := x.(map[string]any)
	a, _ := m["machine"].(string)
	n, _ := m["nom"].(string)
	return a == machine && n == strings.ToLower(nom)
}
