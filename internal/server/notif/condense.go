// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Condensé quotidien des infos (SPEC § 224.13) : les alertes de gravité
// « info » (mise à jour disponible, redémarrage demandé…) ne partent plus
// une par une ; un seul message par jour, à l'heure choisie, les liste.
// Désactivé par défaut : rien ne change tant que l'utilisateur ne le
// coche pas. Les avertissements et les critiques partent toujours tout de
// suite.
//
// Coût : une lecture de la table des alertes (24 h, 200 lignes au plus)
// une fois par jour ; une ligne dans la table des réglages (jour du
// dernier envoi), comme le résumé de la semaine.

// Condense : réglage du condensé.
type Condense struct {
	Actif bool   `json:"actif"`
	Heure string `json:"heure"` // « 08:00 » (fuseau des messages)
}

// CondenseDefaut : désactivé, 8 h si on l'active.
func CondenseDefaut() Condense { return Condense{Heure: "08:00"} }

// Valider : heure HH:MM.
func (c Condense) Valider() error {
	if _, err := minutes(c.Heure); err != nil {
		return fmt.Errorf("condensé des infos : %w", err)
	}
	return nil
}

// cleCondenseDernier : jour du dernier condensé (AAAA-MM-JJ, fuseau des
// messages). Noté avant l'envoi : un envoi raté n'est pas répété.
const cleCondenseDernier = "notif.condense.dernier"

// RaisonCondense : raison de sourdine affichée pour une info gardée pour
// le condensé.
const RaisonCondense = "gardée pour le condensé quotidien des infos"

// condenseActif : les infos attendent le condensé.
func (r *Reglages) condenseActif() bool { return r.Condense != nil && r.Condense.Actif }

// condense : message du condensé s'il est l'heure et qu'il n'est pas déjà
// parti aujourd'hui ; nil sinon (ou s'il n'y a aucune info sur 24 h).
func (g *Aiguilleur) condense(ctx context.Context, r *Reglages, t time.Time) (*Message, error) {
	if !r.condenseActif() {
		return nil, nil
	}
	loc, err := time.LoadLocation(r.Fuseau)
	if err != nil {
		loc = time.Local
	}
	l := t.In(loc)
	h, err := minutes(r.Condense.Heure)
	if err != nil || l.Hour()*60+l.Minute() < h {
		return nil, nil
	}
	aujourdhui := l.Format("2006-01-02")
	var dernier string
	err = g.opt.DB.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleCondenseDernier).Scan(&dernier)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if dernier == aujourdhui {
		return nil, nil
	}
	if _, err := g.opt.DB.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleCondenseDernier, aujourdhui, t.Unix()); err != nil {
		return nil, err
	}
	if dernier == "" {
		return nil, nil // tout juste activé : premier condensé demain, pas tout de suite
	}
	toutes, err := alertes.HistoriquePeriode(ctx, g.opt.DB, t.Add(-24*time.Hour), t, 200)
	if err != nil {
		return nil, err
	}
	var infos []alertes.Alerte
	for _, a := range toutes {
		if a.Gravite == alertes.Info {
			infos = append(infos, a)
		}
	}
	if len(infos) == 0 {
		return nil, nil // rien à dire : pas de message
	}
	return &Message{Le: t, Groupe: "condense-infos", Gravite: alertes.Info, Type: TypeCondense,
		Systeme: texteCondense(i18n.Lire(r.Langue), infos, loc, r.Lien, t)}, nil
}

// TypeCondense : type du message du condensé (historique des envois).
const TypeCondense = "condense"

// texteCondense : une ligne par info, en cours d'abord.
func texteCondense(l i18n.Langue, infos []alertes.Alerte, loc *time.Location, lien string, t time.Time) string {
	var b strings.Builder
	titre := i18n.T(l, "Condensé des infos : 1 alerte sur 24 h")
	if len(infos) > 1 {
		titre = i18n.Tf(l, "Condensé des infos : %d alertes sur 24 h", len(infos))
	}
	b.WriteString("🔵 " + titre + "\n\n")
	ecrire := func(a alertes.Alerte) {
		machine := a.Machine()
		if machine == "" {
			machine = "-"
		}
		texte := a.Resume
		if texte == "" {
			texte = libelleL(l, a.Regle)
		}
		etat := i18n.Tf(l, "en cours depuis %s", dateCourte(l, debutActif(&a).In(loc)))
		if !a.Fin.IsZero() {
			etat = i18n.Tf(l, "finie, durée %s", dureeL(l, a.Fin.Sub(debutActif(&a))))
		}
		fmt.Fprintf(&b, "• %s · %s · %s\n", machine, nettoyerLigne(texte), etat)
	}
	for _, a := range infos {
		if a.Fin.IsZero() {
			ecrire(a)
		}
	}
	for _, a := range infos {
		if !a.Fin.IsZero() {
			ecrire(a)
		}
	}
	if lien != "" {
		fmt.Fprintf(&b, "\n%s/alerts\n", strings.TrimRight(lien, "/"))
	}
	return strings.TrimRight(b.String(), "\n")
}
