// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"database/sql"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/sauvegarde"
)

// Bases compactées la nuit (SPEC § 518), à 4 h dans le fuseau des
// sauvegardes : après celle de la nuit (02:43 par défaut).

const (
	heureCompaction  = 4
	rythmeCompaction = 7 * 24 * time.Hour // par base : pas de réécriture chaque nuit
)

// bases : toutes les bases SQLite du serveur, par nom de fichier.
func (s *Serveur) bases() map[string]*sql.DB {
	out := map[string]*sql.DB{"mirador.db": s.db, "flux.db": s.dbFlux[0], "flux-sortants.db": s.dbFlux[1],
		"crowdsec.db": s.crowdsec.DB, "mail-rapports.db": s.rapports.DB}
	for _, m := range s.mail.Tous() {
		out["mail-"+m.ID+".db"] = m.DB
	}
	return out
}

func (s *Serveur) boucleCompaction(ctx context.Context) {
	faites := map[string]time.Time{}
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.compacterBases(ctx, heuresure.Maintenant(), faites)
		}
	}
}

// compacterBases : une base après l'autre. faites : dernière compaction.
func (s *Serveur) compacterBases(ctx context.Context, t time.Time, faites map[string]time.Time) {
	r, err := sauvegarde.LireReglages(ctx, s.db)
	if err != nil || t.In(r.Lieu()).Hour() != heureCompaction {
		return
	}
	for nom, db := range s.bases() {
		if ctx.Err() != nil {
			return
		}
		if db == nil || t.Sub(faites[nom]) < rythmeCompaction {
			continue
		}
		debut := time.Now()
		n, err := base.Compacter(ctx, db, s.chemin(nom))
		switch {
		case err != nil && ctx.Err() == nil:
			faites[nom] = t.Add(20*time.Hour - rythmeCompaction) // essayée de nouveau la nuit suivante
			s.journal.Warn("place vide d'une base non rendue", "base", nom, "erreur", err)
		case n > 0:
			faites[nom] = t
			s.journal.Info("place vide d'une base rendue au disque", "base", nom, "taille", sauvegarde.FormatTaille(n), "duree", time.Since(debut).Round(time.Millisecond))
		}
	}
}
