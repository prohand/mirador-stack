// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"time"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/marche"
	"mirador-stack/internal/server/console"
	"mirador-stack/internal/server/heuresure"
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
			if err := s.marche.Vivant(heuresure.Maintenant()); err != nil {
				s.journal.Debug("suivi des arrêts", "erreur", err)
			}
			s.prevenirHeure(ctx)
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
	oui, tus := s.marche.Annoncer(heuresure.Maintenant())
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

// delaiHeure : doute plus court que cela, rien n'est envoyé (serveur repris
// après une pause : le parc confirme la nouvelle heure en une minute).
const delaiHeure = 3 * time.Minute

// prevenirHeure : un message quand l'heure du serveur est fausse, un autre si
// des mesures datées du futur font refuser les nouvelles (SPEC § 625).
func (s *Serveur) prevenirHeure(ctx context.Context) {
	e := heuresure.EtatCourant()
	if !e.Douteuse {
		s.heureDite = false
	} else if !s.heureDite && e.Depuis >= delaiHeure {
		l := s.postier.Langue(ctx)
		s.heureDite = s.postier.SignalerServeur(ctx, "heure-mirador", i18n.Tf(l, "⚠️ Mirador : l'heure de son serveur a avancé d'un coup (%s). Mirador garde l'heure d'avant et ne supprime rien.\nÀ faire sur le serveur : timedatectl, puis remettre la synchronisation en marche.",
			e.Machine.In(console.Fuseau()).Format("02/01/2006 15:04")))
	}
	jusqua, bloque := s.met.Bloque()
	if !bloque {
		s.futurDit = false
	} else if !s.futurDit && !e.Douteuse {
		s.journal.Error("des mesures sont datées du futur : les nouvelles sont refusées", "jusqu_au", jusqua.UTC().Format(time.RFC3339))
		l := s.postier.Langue(ctx)
		s.futurDit = s.postier.SignalerServeur(ctx, "mesures-futur", i18n.Tf(l, "⚠️ Mirador : des mesures sont datées du futur, l'heure du serveur a été fausse. Les nouvelles mesures sont refusées jusqu'au %s.\nÀ faire : restaurer la dernière sauvegarde d'avant.",
			jusqua.In(console.Fuseau()).Format("02/01/2006 15:04")))
	}
}

func dureeArret(a marche.Arret) string { return console.DureeArret(a) }

// arrets : pour la page Santé de Mirador.
func (s *Serveur) arrets() []marche.Arret { return s.marche.Arrets() }
