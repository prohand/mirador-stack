// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/flotte"
)

// Bloc « Changements » de la page d'une machine (SPEC § 47) : paquets mis
// à jour, redémarrages, noyau, agent, conteneurs recréés (repérés par le
// serveur), et réglages faits dans l'interface pour la machine (audit).

type ligneChangement struct {
	Le                    time.Time
	Titre, Classe, Detail string
	Source                string
	Genre                 string // changements.Type : Cybersécurité seulement
	Nombre                int    // changements identiques le même jour, regroupés (×N)
	DetailCourt           string // détail coupé (le reste en dépliant)
	Ecart                 string // page d'une alerte : « 12 min avant » (SPEC § 189)
}

type vueChangements struct {
	Lignes    []ligneChangement // regroupées, les plus récentes d'abord
	Recentes  []ligneChangement // montrées d'office
	Anciennes []ligneChangement // repliées (« N plus anciens »)
	Total     int               // changements avant regroupement
	Recent    bool              // au moins un changement depuis 24 h : bloc ouvert d'office
}

// Bloc compact (retour du 19/11 : « prend trop de place ») : 5 lignes
// montrées, le reste replié ; changements identiques du même jour
// regroupés ; détail coupé à 90 caractères.
const (
	changementsMontres = 5
	detailCourtMax     = 90
)

// regrouperChangements : lignes triées (récentes d'abord) ; même jour, même
// type, même détail → une ligne « ×N » (heure de la plus récente).
func regrouperChangements(ls []ligneChangement) []ligneChangement {
	loc := fuseau.Load()
	var out []ligneChangement
	index := map[string]int{}
	for _, l := range ls {
		cle := l.Le.In(loc).Format("2006-01-02") + "\x00" + l.Titre + "\x00" + l.Detail
		if i, ok := index[cle]; ok {
			out[i].Nombre++
			continue
		}
		l.Nombre = 1
		if r := []rune(l.Detail); len(r) > detailCourtMax {
			l.DetailCourt = strings.TrimSpace(string(r[:detailCourtMax])) + "…"
		}
		index[cle] = len(out)
		out = append(out, l)
	}
	return out
}

// dureeChangements : période montrée.
const dureeChangements = 7 * 24 * time.Hour

// classeChangement : couleur de la pastille (même code que les repères).
func classeChangement(typ string) string {
	switch typ {
	case changements.Paquets:
		return "attention"
	case changements.Conteneur:
		return "info"
	case changements.Agent:
		return "ok"
	case changements.Droits, changements.Fichier, changements.Suid:
		return "attention"
	case changements.Compte, changements.Tache:
		return "info"
	}
	return ""
}

// changementsMachineL : le bloc dans la langue l (SPEC § 159). Le détail
// enregistré en base est en français (« Machine redémarrée ») : traduit à
// l'affichage par les modèles du catalogue (« Port ouvert : tcp/%s »…).
func (c *Console) changementsMachineL(ctx context.Context, instance string, t time.Time, l i18n.Langue) *vueChangements {
	v := &vueChangements{Lignes: c.lignesChangements(ctx, instance, t.Add(-dureeChangements), t, 100, l)}
	v.Total = len(v.Lignes)
	for _, l := range v.Lignes {
		if t.Sub(l.Le) < 24*time.Hour {
			v.Recent = true
		}
	}
	v.Lignes = regrouperChangements(v.Lignes)
	v.Recentes = v.Lignes
	if len(v.Lignes) > changementsMontres {
		v.Recentes, v.Anciennes = v.Lignes[:changementsMontres], v.Lignes[changementsMontres:]
	}
	return v
}

// lignesChangements : changements repérés et réglages faits dans
// l'interface pour la machine entre debut et fin, les plus récents
// d'abord, dans la langue l (avant regroupement).
func (c *Console) lignesChangements(ctx context.Context, instance string, debut, fin time.Time, max int, l i18n.Langue) []ligneChangement {
	debut = perimetreDe(ctx).depuisVisible(instance, debut)
	var out []ligneChangement
	if cs, err := changements.Entre(ctx, c.db, instance, debut, fin, max); err == nil {
		for _, x := range cs {
			source := i18n.T(l, "agent")
			if x.Type == changements.Agent {
				source = i18n.T(l, "serveur")
			}
			out = append(out, ligneChangement{Le: x.Le, Titre: i18n.T(l, changements.Titre(x.Type)), Classe: classeChangement(x.Type),
				Detail: i18n.Message(l, x.Detail), Source: source})
		}
	}
	for _, e := range c.auditMachine(ctx, instance, debut, fin, max/2, l) {
		out = append(out, ligneChangement{Le: time.Unix(e.T, 0), Titre: i18n.T(l, "Réglage"), Detail: e.Nom, Source: i18n.T(l, "audit mirador")})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Le.After(out[j].Le) })
	return out
}

// Page d'une alerte (SPEC § 189) : changements de la machine dans les 24 h
// avant le début de l'alerte (et 10 min après : un changement est noté au
// relevé suivant de l'agent), 8 lignes au plus après regroupement.
const (
	avantAlerte      = 24 * time.Hour
	apresAlerte      = 10 * time.Minute
	changementsAvant = 8
)

// changementsAvantAlerte : lignes à montrer sur la page d'une alerte ;
// Ecart dit « 12 min avant » (ou « juste après »).
func (c *Console) changementsAvantAlerte(ctx context.Context, instance string, debut time.Time, l i18n.Langue) []ligneChangement {
	d0, d1 := perimetreDe(ctx).depuisVisible(instance, debut.Add(-avantAlerte)), debut.Add(apresAlerte)
	lignes := c.lignesChangements(ctx, instance, d0, d1, 4*changementsAvant, l)
	// Carnet d'interventions (SPEC § 498).
	is, err := flotte.Interventions(ctx, c.db, instance, d0, d1, changementsAvant)
	c.lectureIncomplete(err, "changementsAvantAlerte")
	for _, i := range is {
		lignes = append(lignes, ligneChangement{Le: i.Le, Titre: i18n.T(l, "Intervention"), Classe: "info", Detail: i.Texte, Source: strings.TrimPrefix(i.Qui, "web:")})
	}
	sort.SliceStable(lignes, func(i, j int) bool { return lignes[i].Le.After(lignes[j].Le) })
	ls := regrouperChangements(lignes)
	if len(ls) > changementsAvant {
		ls = ls[:changementsAvant]
	}
	for i := range ls {
		ecart := debut.Sub(ls[i].Le).Round(time.Minute)
		switch {
		case ecart < 0:
			ls[i].Ecart = i18n.T(l, "juste après")
		case ecart < time.Minute:
			ls[i].Ecart = i18n.T(l, "juste avant")
		default:
			ls[i].Ecart = i18n.Tf(l, "%s avant", i18n.Valeur(l, dureeLisible(ecart)))
		}
	}
	return ls
}

// auditMachine : changements faits dans l'interface pour cette machine
// (hors actions automatiques), du plus ancien au plus récent ; phrases
// dans la langue l.
func (c *Console) auditMachine(ctx context.Context, instance string, debut, fin time.Time, max int, l i18n.Langue) []evenementCourbe {
	var id int64
	if err := c.db.QueryRowContext(ctx, `SELECT id FROM machines WHERE nom = ?`, instance).Scan(&id); err != nil {
		return nil
	}
	porte := "machine:" + strconv.FormatInt(id, 10)
	rows, err := c.db.QueryContext(ctx, `SELECT le, action, objet FROM audit WHERE le >= ? AND le <= ? AND (objet = ? OR objet = ? OR objet LIKE ?)
		AND qui NOT IN ('mirador', 'auto') AND action != 'machine_carnet' ORDER BY le LIMIT ?`, debut.Unix(), fin.Unix(), instance, porte, porte+" %", max)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []evenementCourbe
	for rows.Next() {
		var le int64
		var action, objet string
		if rows.Scan(&le, &action, &objet) == nil {
			out = append(out, evenementCourbe{T: le, Nom: phraseAuditL(l, action, objet)})
		}
	}
	c.lectureIncomplete(rows.Err(), "auditMachine")
	return out
}
