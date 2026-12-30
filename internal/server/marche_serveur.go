// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"time"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/console"
	"mirador-stack/internal/server/marche"
)

// prevenirIncident : une tâche de fond s'est arrêtée sur une erreur et a été
// relancée (SPEC § 552). Une fois par tâche et par heure au plus.
func (s *Serveur) prevenirIncident(i gardien.Incident) {
	ctx, fin := context.WithTimeout(context.Background(), time.Minute)
	defer fin()
	l := s.postier.Langue(ctx)
	s.postier.SignalerServeur(ctx, "tache="+i.Tache, i18n.Tf(l, "⚠️ Mirador : une erreur imprévue a touché « %s ». Le reste continue, et cette partie repart toute seule.\nErreur : %s\nDétail : journal du serveur et page Santé de Mirador.",
		i18n.T(l, i.Tache), i.Erreur))
}

// boucleMarche : prévient d'un arrêt imprévu, puis note chaque minute que le
// serveur tourne (SPEC § 553).
func (s *Serveur) boucleMarche(ctx context.Context) {
	if s.marche == nil {
		return
	}
	s.annoncerArret(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.marche.Vivant(time.Now()); err != nil {
				s.journal.Debug("suivi des arrêts", "erreur", err)
			}
		}
	}
}

func (s *Serveur) annoncerArret(ctx context.Context) {
	a := s.arret
	s.arret = nil // une fois, même si la tâche est relancée
	if a == nil || !a.Imprevu() {
		return
	}
	s.journal.Error("Mirador s'était arrêté sans qu'on le demande", "cause", a.Cause, "detail", a.Detail,
		"arrete_le", time.Unix(a.Le, 0).UTC().Format(time.RFC3339), "duree", a.Duree().String())
	oui, tus := s.marche.Annoncer(time.Now())
	if !oui {
		return
	}
	l := s.postier.Langue(ctx)
	zone := console.Fuseau()
	texte := i18n.Tf(l, "⚠️ Mirador s'est arrêté tout seul le %s, puis a redémarré (%s sans surveillance).\nCause : %s.",
		time.Unix(a.Le, 0).In(zone).Format("02/01 15:04"), i18n.Valeur(l, dureeArret(*a)), i18n.T(l, console.CauseArret(*a)))
	if a.Detail != "" {
		texte += "\n" + a.Detail
	}
	if tus > 0 {
		texte += "\n" + i18n.Tf(l, "%d autre(s) arrêt(s) depuis le dernier message.", tus)
	}
	s.postier.SignalerServeur(ctx, "arret-mirador", texte)
}

func dureeArret(a marche.Arret) string { return console.DureeArret(a) }

// arrets : pour la page Santé de Mirador.
func (s *Serveur) arrets() []marche.Arret { return s.marche.Arrets() }
