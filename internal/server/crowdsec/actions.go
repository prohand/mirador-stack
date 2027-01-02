// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"time"

	"mirador-stack/internal/server/heuresure"
)

// Bannir, débannir, effacer : les seules écritures dans CrowdSec, toujours
// demandées par quelqu'un.

// ErrPermise : l'adresse est dans une liste blanche de CrowdSec.
type ErrPermise struct{ Raison string }

func (e ErrPermise) Error() string {
	return "dans une liste blanche de CrowdSec : pas bannie (" + e.Raison + ")"
}

// Mesure à prendre contre une adresse ou une plage.
type Mesure struct {
	Cible  netip.Prefix
	Genre  string // Genres
	Raison string
	Duree  time.Duration
}

// Genres de mesure que mirador sait demander. Un captcha n'agit que si le
// bouncer sait en montrer un.
var Genres = []string{"ban", "captcha"}

func (m Mesure) valeur() string {
	if m.Cible.IsSingleIP() {
		return m.Cible.Addr().String()
	}
	return m.Cible.String()
}

var errPasRegle = errors.New("CrowdSec n'est pas réglé, ou la fonction est éteinte") //nolint:staticcheck // nom propre

// pret : le CrowdSec demandé, 0 : tous.
func (s *Suivi) pret(ctx context.Context, serveur int64) (l []*source, err error) {
	if err := s.Synchroniser(ctx); err != nil {
		return nil, err
	}
	if !s.Regle() {
		return nil, errPasRegle
	}
	for _, x := range s.liste() {
		if serveur == 0 || x.id == serveur {
			l = append(l, x)
		}
	}
	if len(l) == 0 {
		return nil, errPasRegle
	}
	return l, nil
}

// nommer : l'erreur dit quel CrowdSec, s'il y en a plusieurs.
func (s *Suivi) nommer(x *source, err error) error {
	if err == nil || len(s.liste()) < 2 {
		return err
	}
	return fmt.Errorf("%s : %w", s.etatDe(x).Titre(), err)
}

// Bannir une adresse ou une plage dans un CrowdSec, ou dans tous (0).
// L'appelant a déjà vérifié que ce n'est pas une adresse à protéger.
func (s *Suivi) Bannir(ctx context.Context, serveur int64, m Mesure, t time.Time) error {
	if m.Duree < time.Minute || m.Duree > DureeMax {
		return errors.New("durée : d'une minute à un an")
	}
	if !slices.Contains(Genres, m.Genre) {
		return errors.New("mesure inconnue")
	}
	m.Raison = nettoyer(m.Raison, maxTexte)
	l, err := s.pret(ctx, serveur)
	if err != nil {
		return err
	}
	// CrowdSec ne regarde pas ses listes blanches pour un ajout à la main. Tous
	// sont interrogés avant le premier bannissement.
	clients := make([]*client, len(l))
	for i, x := range l {
		if clients[i], err = s.client(ctx, x); err != nil {
			return s.nommer(x, err)
		}
		oui, pourquoi, err := clients[i].permise(ctx, m.valeur())
		if err != nil && !errors.Is(err, errAbsent) {
			return s.nommer(x, err)
		}
		if oui {
			return s.nommer(x, ErrPermise{pourquoi})
		}
	}
	defer s.Demander()
	var errs []error
	for i, x := range l {
		if err := clients[i].bannir(ctx, m, t); err != nil {
			errs = append(errs, s.nommer(x, err))
			continue
		}
		s.montrer(ctx, x, clients[i], t)
	}
	return errors.Join(errs...)
}

// montrer : ce qui vient d'être banni se voit tout de suite. Une lecture est
// déjà en cours, ou celle-ci rate : la suivante, déjà demandée, le montrera.
func (s *Suivi) montrer(ctx context.Context, x *source, c *client, t time.Time) {
	if !x.tour.TryLock() {
		return
	}
	defer x.tour.Unlock()
	if !s.suivie(x) {
		return
	}
	_, err := s.prendre(ctx, x.id, c, url.Values{"since": {ilYA(recouvre)}}, t, nil)
	if err == nil {
		err = s.relireActives(ctx, t)
	}
	if err != nil {
		s.Journal.Warn("relecture après un bannissement", "erreur", err)
	}
}

// Debannir : toutes les décisions sur cette valeur exacte, dans chaque CrowdSec
// qui en a. Rend leur nombre.
func (s *Suivi) Debannir(ctx context.Context, valeur string) (total int, err error) {
	l, err := s.pret(ctx, 0)
	if err != nil {
		return 0, err
	}
	enCours, err := s.lireDecisions(ctx, `d.valeur = ?1 AND d.fin > ?2`, valeur, heuresure.Maintenant().Unix())
	if err != nil {
		return 0, err
	}
	if len(enCours) > 0 { // un CrowdSec en panne qui ne l'a pas bannie ne gêne pas
		l = slices.DeleteFunc(l, func(x *source) bool {
			return !slices.ContainsFunc(enCours, func(d Decision) bool { return d.Serveur() == x.id })
		})
	}
	var errs []error
	t := heuresure.Maintenant()
	for _, x := range l {
		n, err := s.leverDans(ctx, x, valeur, enCours)
		total += n
		if err != nil {
			errs = append(errs, s.nommer(x, err))
			continue
		}
		// Montré tout de suite, sans attendre la lecture suivante.
		bas, haut := numeros(x.id)
		if _, err := s.DB.ExecContext(ctx, `UPDATE decisions SET fin = ?1, levee = 1 WHERE valeur = ?2 AND fin > ?1 AND id BETWEEN ?3 AND ?4`, t.Unix(), valeur, bas, haut); err != nil {
			errs = append(errs, err)
		}
	}
	s.Demander()
	return total, errors.Join(append(errs, s.relireActives(ctx, t))...)
}

func (s *Suivi) leverDans(ctx context.Context, x *source, valeur string, enCours []Decision) (int, error) {
	c, err := s.client(ctx, x)
	if err != nil {
		return 0, err
	}
	n, err := c.lever(ctx, valeur)
	if err != nil || n > 0 {
		return n, err
	}
	bas, _ := numeros(x.id) // écrite autrement dans CrowdSec (IPv6 longue…) : par numéro
	for _, d := range enCours {
		if d.Serveur() != x.id {
			continue
		}
		if err := c.leverUne(ctx, d.ID-bas); err != nil && !errors.Is(err, errAbsent) {
			return n, err
		}
		n++
	}
	return n, nil
}

// delaiEffacer : temps laissé aux bouncers pour apprendre la fin d'un
// bannissement. Une décision effacée avant ne leur est jamais annoncée comme
// finie : ils garderaient l'adresse bloquée.
const delaiEffacer = 2 * time.Minute

var (
	errEncoreBannie = errors.New("bannissement en cours, ou fini depuis moins de deux minutes : débannir d'abord, puis attendre que vos machines l'apprennent")
	errPasConfiance = errors.New("CrowdSec ne supprime que pour ses adresses de confiance : ajouter celle du serveur Mirador à « trusted_ips » (api, server) dans sa configuration, puis le redémarrer") //nolint:staticcheck // nom propre
)

// Effacer des alertes, dans CrowdSec et dans mirador. Rend le nombre effacé
// avant une éventuelle erreur.
func (s *Suivi) Effacer(ctx context.Context, ids []int64, t time.Time) (n int, err error) {
	l, err := s.pret(ctx, 0)
	if err != nil {
		return 0, err
	}
	var choisies []*Alerte
	for _, id := range ids { // tout est vérifié avant la première
		a, err := s.Une(ctx, id)
		if err != nil {
			return 0, err
		}
		if a == nil {
			continue // déjà effacée
		}
		for _, d := range a.Decisions {
			if d.Fin > t.Add(-delaiEffacer).Unix() {
				return 0, errEncoreBannie
			}
		}
		choisies = append(choisies, a)
	}
	for _, a := range choisies {
		i := slices.IndexFunc(l, func(x *source) bool { return x.id == a.Serveur() })
		if i < 0 {
			continue
		}
		if err := s.effacerDans(ctx, l[i], a, t); err != nil {
			return n, s.nommer(l[i], err)
		}
		n++
	}
	return n, nil
}

func (s *Suivi) effacerDans(ctx context.Context, x *source, a *Alerte, t time.Time) error {
	c, err := s.client(ctx, x)
	if err != nil {
		return err
	}
	// Une lecture en cours pourrait remettre l'alerte juste après.
	for !x.tour.TryLock() {
		select {
		case <-ctx.Done():
			return errors.New("lecture de CrowdSec en cours : réessayer dans une minute")
		case <-time.After(100 * time.Millisecond):
		}
	}
	defer x.tour.Unlock()
	bas, _ := numeros(x.id)
	// CrowdSec garde ses alertes moins longtemps que mirador. S'il est reparti
	// d'une base vide, ce numéro peut être celui d'une autre alerte.
	y, err := c.une(ctx, a.ID-bas)
	if err != nil && !errors.Is(err, errAbsent) {
		return err
	}
	if err == nil {
		if z, ok := convertir(y, x.id, t); ok && z.T == a.T && z.Valeur == a.Valeur && z.Scenario == a.Scenario {
			err = c.effacer(ctx, a.ID-bas)
			if errors.Is(err, errRefus) {
				return errPasConfiance
			}
			if err != nil && !errors.Is(err, errAbsent) {
				return err
			}
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{`DELETE FROM alertes WHERE id = ?`, `DELETE FROM decisions WHERE alerte = ?`} {
		if _, err := tx.ExecContext(ctx, q, a.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
