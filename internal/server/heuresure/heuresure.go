// SPDX-License-Identifier: GPL-3.0-or-later

// Package heuresure : l'heure du serveur, à l'abri d'un bond en avant
// (SPEC § 625).
//
// Une horloge fausse pendant une minute (pile morte, serveur NTP déréglé,
// machine virtuelle reprise) suffisait à tout abîmer : historique effacé
// comme « trop vieux », mesures rangées dans le futur, puis toutes les vraies
// refusées pendant des jours, sauvegardes et lectures quotidiennes remises à
// la date fausse.
//
// L'heure avance normalement comme l'horloge monotone, qui ne saute jamais.
// Un bond de plus d'une heure est donc douteux : Maintenant continue sur
// l'heure d'avant, le temps de savoir. Elle est acceptée si :
//   - au moins deux machines du parc donnent la nouvelle heure, et nettement
//     plus que l'ancienne (serveur mis en pause puis repris) ;
//   - ou personne ne donne l'ancienne pendant 30 minutes (2 minutes au
//     démarrage : Mirador était arrêté depuis plus d'un jour).
//
// Un recul est accepté tout de suite : il n'efface rien.
//
// Coût : une addition par lecture ; rien n'est écrit sur le disque.
package heuresure

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// Seuil : écart au-delà duquel l'heure est douteuse. Un changement d'heure
	// d'été n'en est pas un (heure universelle).
	Seuil = time.Hour
	// seuilDemarrage : arrêt plus long que le retard accepté par la base des
	// mesures (24 h) ; en dessous, une heure fausse n'abîme rien.
	seuilDemarrage = 25 * time.Hour
	attenteVotes   = time.Minute
	attenteSeule   = 30 * time.Minute
	attenteDepart  = 2 * time.Minute
	votantsMin     = 2
	avisFrais      = 2 * time.Minute
	ecartAvis      = 10 * time.Minute // comme ingestion.LimitesHorloge.Maximum
	maxAvis        = 10_000
	// attentePurge : après une nouvelle heure acceptée, rien n'est encore
	// effacé pour son âge : le temps de voir si elle était bonne.
	attentePurge = 24 * time.Hour
)

// repere : une heure connue et l'instant monotone où elle l'était.
type repere struct {
	t    time.Time
	mono time.Duration
}

func (r repere) a(mono time.Duration) time.Time { return r.t.Add(mono - r.mono) }

type avis struct {
	pour bool // la machine donne la nouvelle heure ; faux : l'ancienne
	mono time.Duration
}

// Suivi : l'heure sûre d'un serveur.
type Suivi struct {
	mur     func() time.Time
	ecoule  func() time.Duration // horloge monotone
	journal *slog.Logger

	mu     sync.Mutex
	sur    repere
	avant  *repere // l'heure d'avant un recul : y revenir n'est pas un bond
	doute  bool
	depart bool // doute né au démarrage
	depuis time.Duration
	avis   map[int64]avis
	// acceptee : dernière fois qu'un bond a été accepté (nil : jamais).
	acceptee *time.Duration
}

// Etat : pour prévenir l'utilisateur.
type Etat struct {
	Douteuse bool
	Ecart    time.Duration // heure de la machine moins heure gardée
	Depuis   time.Duration // temps vraiment passé dans le doute
	Gardee   time.Time     // heure gardée
	Machine  time.Time     // heure de la machine
}

// HorlogeMachine : l'heure donnée par la machine. Remplacée par les essais du
// serveur, avant son démarrage.
var HorlogeMachine = time.Now

// Nouveau : derniere est la dernière heure où le serveur marchait (zéro :
// premier démarrage, aucune comparaison possible).
func Nouveau(derniere time.Time, journal *slog.Logger) *Suivi {
	debut := time.Now()
	return nouveau(derniere, journal, HorlogeMachine, func() time.Duration { return time.Since(debut) })
}

func nouveau(derniere time.Time, journal *slog.Logger, mur func() time.Time, ecoule func() time.Duration) *Suivi {
	s := &Suivi{mur: mur, ecoule: ecoule, journal: journal}
	t, mono := mur(), ecoule()
	s.sur = repere{t, mono}
	if !derniere.IsZero() && t.Sub(derniere) > seuilDemarrage {
		s.sur.t, s.depart = derniere.Round(0), true
	}
	return s
}

// Maintenant : l'heure de la machine, ou l'heure gardée si celle de la
// machine est douteuse.
func (s *Suivi) Maintenant() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, _ := s.lire()
	return t
}

// lire : l'heure à suivre et celle de la machine. Verrou pris.
func (s *Suivi) lire() (sure, machine time.Time) {
	t, mono := s.mur(), s.ecoule()
	gardee := s.sur.a(mono)
	ecart := t.Sub(gardee)
	if ecart <= Seuil {
		if s.doute {
			s.journal.Info("l'heure du serveur est revenue, rien n'a été rangé à la mauvaise heure", "heure", t.UTC().Format(time.RFC3339))
			s.doute, s.avis = false, nil
		}
		if ecart < -Seuil {
			s.avant = &repere{gardee.Round(0), mono}
		}
		s.sur, s.depart = repere{t, mono}, false
		return t, t
	}
	if s.avant != nil && t.Sub(s.avant.a(mono)).Abs() <= Seuil {
		s.avant = nil
		return s.accepter(t, mono), t
	}
	if !s.doute {
		s.doute, s.depuis, s.avis = true, mono, map[int64]avis{}
		s.journal.Warn("l'heure du serveur a avancé d'un coup : l'heure d'avant est gardée le temps de vérifier",
			"heure_machine", t.UTC().Format(time.RFC3339), "heure_gardee", gardee.UTC().Format(time.RFC3339))
	}
	pour, contre := s.compter(mono)
	age, seule := mono-s.depuis, attenteSeule
	if s.depart {
		seule = attenteDepart
	}
	if age >= attenteVotes && pour >= votantsMin && pour > 2*contre || age >= seule && contre == 0 {
		s.journal.Info("nouvelle heure du serveur acceptée", "heure", t.UTC().Format(time.RFC3339), "machines", pour)
		return s.accepter(t, mono), t
	}
	return gardee.Round(0), t
}

func (s *Suivi) accepter(t time.Time, mono time.Duration) time.Time {
	s.sur, s.doute, s.depart, s.avis, s.acceptee = repere{t, mono}, false, false, nil, &mono
	return t
}

func (s *Suivi) compter(mono time.Duration) (pour, contre int) {
	for _, a := range s.avis {
		switch {
		case mono-a.mono > avisFrais:
		case a.pour:
			pour++
		default:
			contre++
		}
	}
	return pour, contre
}

// Noter : heure donnée par une machine du parc (à chaque envoi). Elle ne sert
// qu'en cas de doute.
func (s *Suivi) Noter(machine int64, heure time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sure, t := s.lire()
	if !s.doute {
		return
	}
	_, connue := s.avis[machine]
	if !connue && len(s.avis) >= maxAvis {
		return
	}
	switch {
	case heure.Sub(t).Abs() <= ecartAvis:
		s.avis[machine] = avis{true, s.ecoule()}
	case heure.Sub(sure).Abs() <= ecartAvis:
		s.avis[machine] = avis{false, s.ecoule()}
	}
}

// Indecise : heure douteuse, et aucune machine pour dire que l'ancienne était
// la bonne. Juger les alertes attend : si le serveur sort d'une pause, tout
// le parc paraîtrait muet.
func (s *Suivi) Indecise() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lire()
	if !s.doute {
		return false
	}
	_, contre := s.compter(s.ecoule())
	return contre == 0
}

// PurgePermise : effacer ce qui est trop vieux est sans risque.
func (s *Suivi) PurgePermise() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lire()
	return !s.doute && (s.acceptee == nil || s.ecoule()-*s.acceptee >= attentePurge)
}

// Etat : où on en est.
func (s *Suivi) Etat() Etat {
	s.mu.Lock()
	defer s.mu.Unlock()
	sure, t := s.lire()
	if !s.doute {
		return Etat{Gardee: t, Machine: t}
	}
	return Etat{Douteuse: true, Ecart: t.Sub(sure), Depuis: s.ecoule() - s.depuis, Gardee: sure, Machine: t}
}

// --- Serveur en marche ---------------------------------------------------------------

var courant atomic.Pointer[Suivi]

// Installer : ce suivi devient celui du programme.
func (s *Suivi) Installer() { courant.Store(s) }

// Maintenant : l'heure à suivre pour tout ce qui range, efface ou planifie.
// Sans serveur en marche (commandes, essais) : l'heure de la machine.
func Maintenant() time.Time {
	if s := courant.Load(); s != nil {
		return s.Maintenant()
	}
	return time.Now()
}

// Noter : voir Suivi.Noter.
func Noter(machine int64, heure time.Time) {
	if s := courant.Load(); s != nil {
		s.Noter(machine, heure)
	}
}

// Indecise : voir Suivi.Indecise.
func Indecise() bool {
	s := courant.Load()
	return s != nil && s.Indecise()
}

// PurgePermise : voir Suivi.PurgePermise.
func PurgePermise() bool {
	s := courant.Load()
	return s == nil || s.PurgePermise()
}

// PourPurger : l'instant à partir duquel compter « trop vieux ». Tant que
// l'heure n'est pas sûre, 1970 : rien n'est trop vieux, et les plafonds de
// nombre ou de taille, eux, s'appliquent toujours.
func PourPurger(t time.Time) time.Time {
	if PurgePermise() {
		return t
	}
	return time.Unix(0, 0)
}

// EtatCourant : voir Suivi.Etat.
func EtatCourant() Etat {
	if s := courant.Load(); s != nil {
		return s.Etat()
	}
	return Etat{}
}
