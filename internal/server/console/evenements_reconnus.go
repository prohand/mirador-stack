// SPDX-License-Identifier: GPL-3.0-or-later

package console

// Alertes d'un événement passé (SPEC § 606) : compte, droits d'administration,
// fichier sensible, tâche système, nouveau fichier root. Rien n'est en panne :
// l'alerte est tenue 24 h pour être vue. « C'est moi », ou « Clore » son
// incident, la ferme tout de suite ; sinon la page dit quand elle se fermera.

import (
	"context"
	"strconv"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/notif"
)

// reglesChangement : règle → type du changement qu'elle signale.
var reglesChangement = map[string]string{
	"CompteModifie":          changements.Compte,
	"DroitsAdminDonnes":      changements.Droits,
	"FichierSensibleModifie": changements.Fichier,
	"TacheSystemeModifiee":   changements.Tache,
	"DroitsRootNouveau":      changements.Suid,
}

// changementDe : le changement dont parle une alerte ; false pour une autre règle.
func changementDe(a *alertes.Alerte) (changements.Cle, bool) {
	k := changements.Cle{Machine: a.Etiquettes.Get("instance"), Type: reglesChangement[a.Regle], Detail: a.Etiquettes.Get("detail")}
	return k, k.Type != "" && k.Machine != "" && k.Detail != ""
}

// evenementPasse : ce que montre la page pour une telle alerte.
type evenementPasse struct {
	Vu      int64  // dernier changement noté à l'affichage (changements.DernierID)
	SeFerme string // « Se ferme seule demain à 20:29 » ; vide : pas connu
}

// evenementsPasses : numéro d'alerte → événement. Rien n'est lu en base s'il
// n'y a pas d'alerte de ce genre.
func (c *Console) evenementsPasses(ctx context.Context, l i18n.Langue, as []alertes.Alerte, t time.Time) map[int64]*evenementPasse {
	out := map[int64]*evenementPasse{}
	var derniers map[changements.Cle]time.Time
	var vu int64
	for i := range as {
		k, ok := changementDe(&as[i])
		if !ok || as[i].Etat != alertes.Active {
			continue
		}
		if derniers == nil {
			var err error
			// Le numéro d'abord : un changement noté entre les deux lectures
			// n'est pas compté comme vu.
			if vu, err = changements.DernierID(ctx, c.db); err == nil {
				derniers, err = changements.DerniersAAlerter(ctx, c.db, t)
			}
			if err != nil {
				c.journal.Warn("alertes d'événement", "erreur", err)
				return out
			}
		}
		e := &evenementPasse{Vu: vu}
		if le, ok := derniers[k]; ok {
			e.SeFerme = texteSeFerme(l, le.Add(changements.DureeAlerte+alertes.Rattrapage), t)
		}
		out[as[i].ID] = e
	}
	return out
}

// texteSeFerme : toujours aujourd'hui ou demain (24 h au plus).
func texteSeFerme(l i18n.Langue, fin, t time.Time) string {
	fin, t = fin.In(fuseau.Load()), t.In(fuseau.Load())
	if fin.YearDay() == t.YearDay() {
		return i18n.Tf(l, "Se ferme seule aujourd'hui vers %s", fin.Format("15:04"))
	}
	return i18n.Tf(l, "Se ferme seule demain vers %s", fin.Format("15:04"))
}

// fermerEvenements : parmi ces alertes, celles d'un événement passé sont
// reconnues (le nom est gardé sur l'alerte et sur le changement) et fermées.
// vu : dernier changement affiché ; un plus récent alertera de nouveau.
// Renvoie combien d'alertes sont concernées.
func (c *Console) fermerEvenements(q *req, ids []int64, commentaire string) (int, error) {
	ctx := q.r.Context()
	vu, err := strconv.ParseInt(q.r.PostFormValue("vu"), 10, 64)
	if err != nil || vu <= 0 {
		if vu, err = changements.DernierID(ctx, c.db); err != nil {
			return 0, err
		}
	}
	var faites []int64
	var cles []changements.Cle
	for _, id := range ids {
		a, err := alertes.LireAlerte(ctx, c.db, id)
		if err != nil {
			return 0, err
		}
		if k, ok := changementDe(&a); ok && a.Etat == alertes.Active {
			faites, cles = append(faites, id), append(cles, k)
		}
	}
	if len(faites) == 0 {
		return 0, nil
	}
	for _, id := range faites {
		if err := notif.Acquitter(ctx, c.db, id, q.qui(), commentaire, time.Time{}, q.t); err != nil {
			return 0, err
		}
	}
	if err := c.reconnaitre(ctx, cles, vu, q.qui()); err != nil {
		return 0, err
	}
	if c.opt.Alertes != nil {
		c.opt.Alertes.Fermer(ctx, faites...)
	}
	return len(faites), nil
}

func (c *Console) reconnaitre(ctx context.Context, cles []changements.Cle, vu int64, qui string) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for _, k := range cles {
		if err := changements.Reconnaitre(ctx, tx, k, vu, qui); err != nil {
			return err
		}
	}
	return tx.Commit()
}
