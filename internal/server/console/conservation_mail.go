// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"mirador-stack/internal/server/messagerie"
)

// Réglages › Conservation : les messages des serveurs de messagerie (SPEC
// § 418). La même durée que dans les réglages de chaque serveur ; elle était
// introuvable d'ici. Leurs noms ne sont montrés qu'aux administrateurs.

type mailGarde struct {
	ID, Nom, Genre string
	Jours          int
	Choix          []int
	Taille         int64
	Garde          string // âge du plus vieux message ; vide : inconnu
}

var joursMail = []int{1, 3, 7, 14, 30}

func (c *Console) mailsGardes(ctx context.Context, q *req) (out []mailGarde) {
	if c.opt.Messagerie == nil {
		return nil
	}
	l, err := messagerie.LireReglages(ctx, c.db)
	c.lectureRatee(ctx, "conservation : messagerie", err)
	for _, r := range l {
		x := mailGarde{ID: r.ID, Nom: r.Nom, Genre: nomGenre(r.Genre), Jours: r.Jours, Taille: tailleFichiers(c.opt.Donnees, "mail-"+r.ID+".db")}
		if x.Choix = slices.Clone(joursMail); !slices.Contains(x.Choix, r.Jours) { // réglée sur la page Messagerie
			x.Choix = append(x.Choix, r.Jours)
			slices.Sort(x.Choix)
		}
		if s := c.opt.Messagerie.Un(r.ID); s != nil {
			var ancien int64
			if s.DB.QueryRowContext(ctx, `SELECT coalesce(min(t), 0) FROM messages`).Scan(&ancien) == nil && ancien > 0 && ancien < q.t.Unix() {
				x.Garde = q.V(dureeLisible(q.t.Sub(time.Unix(ancien, 0))))
			}
		}
		out = append(out, x)
	}
	return out
}

// garderMails : une durée plus courte efface des messages, donc code 2FA
// comme pour les autres données de la page.
func (c *Console) garderMails(q *req, f champs) error {
	if c.opt.Messagerie == nil {
		return errors.New("aucun serveur réglé")
	}
	l, err := messagerie.LireReglages(q.r.Context(), c.db)
	if err != nil {
		return err
	}
	change, baisse := map[string]int{}, false
	for _, r := range l {
		brut := f.texte("jours_" + r.ID)
		if brut == "" { // ajouté entre-temps
			continue
		}
		n, err := strconv.Atoi(brut)
		if err != nil || n < 1 || n > messagerie.JoursMax {
			return errors.New("conservation : entre 1 et 30 jours")
		}
		if n != r.Jours {
			change[r.ID], baisse = n, baisse || n < r.Jours
		}
	}
	if baisse {
		if err := c.verifierCode(q); err != nil {
			return err
		}
	}
	for id, n := range change {
		if err := c.changerServeurs(q, "mail_conservation", id, func(l []messagerie.Reglage, i int) ([]messagerie.Reglage, error) {
			l[i].Jours = n
			return l, nil
		}); err != nil {
			return err
		}
	}
	return nil
}
