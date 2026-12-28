// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Stat d'une boîte ou d'un alias.
type Stat struct {
	Adresse                 string
	Alias                   bool
	Recus, Envoyes, Echecs  int
	Dest                    int // destinataires de ses envois
	DernierRecu, DernierEnv int64
}

// Statistiques par boîte et par alias, sur les messages gardés ; les plus
// actives d'abord. Calculées à l'ouverture de la page : rien de plus sur le
// disque.
func (s *Suivi) Statistiques(ctx context.Context, debut time.Time, limite int) (boites, alias []Stat, err error) {
	m := map[string]*Stat{}
	une := func(a string) *Stat {
		a = strings.ToLower(a)
		if m[a] == nil {
			m[a] = &Stat{Adresse: a}
		}
		return m[a]
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var a string
		var n int
		var t int64
		if err := scan(&a, &n, &t); err != nil {
			return err
		}
		x := une(a)
		x.Recus, x.DernierRecu = x.Recus+n, max(x.DernierRecu, t)
		return nil
	}, `SELECT d.adresse, count(*), max(d.t) FROM messages m JOIN destinataires d ON d.message = m.id
		WHERE m.t >= ? AND m.sens IN ('recu', 'interne') AND d.statut = 'sent' GROUP BY d.adresse`, debut.Unix())
	if err != nil {
		return nil, nil, err
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var a string
		var n, dest, rates int
		var t int64
		if err := scan(&a, &n, &dest, &rates, &t); err != nil {
			return err
		}
		x := une(a)
		x.Envoyes, x.Dest, x.Echecs, x.DernierEnv = x.Envoyes+n, x.Dest+dest, x.Echecs+rates, max(x.DernierEnv, t)
		return nil
	}, `SELECT compte, count(*), sum(nb_dest), sum(etat IN ('echec', 'rejete')), max(t) FROM messages WHERE t >= ? AND compte != '' GROUP BY compte`, debut.Unix())
	if err != nil {
		return nil, nil, err
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		x := Stat{Alias: true}
		if err := scan(&x.Adresse, &x.Recus, &x.DernierRecu); err != nil {
			return err
		}
		alias = append(alias, x)
		return nil
	}, `SELECT lower(d.alias), count(DISTINCT m.id), max(d.t) FROM messages m JOIN destinataires d ON d.message = m.id
		WHERE m.t >= ? AND d.alias != '' AND d.statut = 'sent' GROUP BY lower(d.alias) ORDER BY 2 DESC, 1 LIMIT ?`, debut.Unix(), limite)
	if err != nil {
		return nil, nil, err
	}
	for _, x := range m {
		boites = append(boites, *x)
	}
	slices.SortFunc(boites, func(a, b Stat) int {
		if d := (b.Recus + b.Envoyes) - (a.Recus + a.Envoyes); d != 0 {
			return d
		}
		return strings.Compare(a.Adresse, b.Adresse)
	})
	return boites[:min(len(boites), limite)], alias, nil
}

// Pic d'envoi : bien plus que d'habitude.
type Pic struct {
	Compte string
	N, Max int // destinataires de la dernière heure ; plus grosse heure d'avant
}

const (
	picMin     = 30
	attaqueMin = 50 // mots de passe refusés en une heure
	picFois    = 3
	picRecul   = 2 * 86400 // il faut connaître l'habitude
)

// Pics : comptes dont la dernière heure dépasse trois fois la plus chargée de
// la semaine.
func (s *Suivi) Pics(ctx context.Context, t time.Time) (l []Pic, err error) {
	h := t.Unix() - 3600
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var p Pic
		if err := scan(&p.Compte, &p.N, &p.Max); err != nil {
			return err
		}
		l = append(l, p)
		return nil
	}, `WITH heures AS (SELECT compte, (?1 - t) / 3600 AS h, sum(nb_dest) AS n FROM messages WHERE t > ?1 - 7 * 86400 AND t <= ?1 AND compte != '' GROUP BY compte, h)
		SELECT a.compte, a.n, coalesce((SELECT max(b.n) FROM heures b WHERE b.compte = a.compte AND b.h > 0), 0) AS avant FROM heures a
		WHERE a.h = 0 AND a.n >= ?2 AND a.n >= ?3 * coalesce((SELECT max(b.n) FROM heures b WHERE b.compte = a.compte AND b.h > 0), 0)
		AND min(coalesce((SELECT min(t) FROM messages), ?1), coalesce((SELECT CAST(valeur AS INTEGER) FROM lecture WHERE cle = 'debut'), ?1)) <= ?1 - ?4 ORDER BY a.n DESC LIMIT 20`, h+3600, picMin, picFois, picRecul)
	return l, err
}

// Attaque : mots de passe refusés dans la plus grosse heure du dernier jour, si
// elle dépasse nettement l'habitude ; sinon 0 (SPEC § 486). Heures rondes : le
// chiffre ne bouge pas d'une minute à l'autre. La journée d'avant devient
// l'habitude : une alerte par jour au plus.
func (s *Suivi) Attaque(ctx context.Context, t time.Time) (n int, err error) {
	// Rien gardé d'hier : l'habitude ne peut pas être connue.
	if r, err := LireReglage(ctx, s.Reglages, s.ID); err != nil || r.Jours < 2 {
		return 0, err
	}
	return n, s.DB.QueryRowContext(ctx, `WITH heures AS (SELECT ?1 / 3600 - t / 3600 AS h, count(*) AS n FROM echecs WHERE t > ?1 - 8 * 86400 AND t <= ?1 GROUP BY h),
		x AS (SELECT coalesce(max(n) FILTER (WHERE h < 24), 0) AS jour, coalesce(max(n) FILTER (WHERE h >= 24), 0) AS avant FROM heures)
		SELECT iif(jour >= ?2 AND jour >= ?3 * avant AND coalesce((SELECT CAST(valeur AS INTEGER) FROM lecture WHERE cle = 'debut'), ?1) <= ?1 - ?4, jour, 0) FROM x`,
		t.Unix(), attaqueMin, picFois, picRecul).Scan(&n)
}

// --- Version publiée -------------------------------------------------------------

var depots = map[string]string{Mailcow: "mailcow/mailcow-dockerized", Stalwart: "stalwartlabs/stalwart"}

// lireDerniere : version publiée par l'éditeur, une fois par jour. Rien n'est
// envoyé, pas même la version installée. Un échec n'a pas d'importance : on
// recommence une heure après.
func (s *Suivi) lireDerniere(ctx context.Context, t time.Time, genre string) {
	if s.Publiee == nil || t.Before(s.version) {
		return
	}
	s.version = t.Add(time.Hour)
	v, err := s.Publiee(ctx, depots[genre])
	if err != nil {
		s.Journal.Debug("messagerie : version publiée", "erreur", err)
		return
	}
	s.version = t.Add(24 * time.Hour)
	s.poser(func(e *Etat) { e.Derniere = nettoyer(v, 30) })
}

// reVersion : « 2026-12a ».
var reVersion = regexp.MustCompile(`^2[0-9]{3}-[0-9]{2}[a-z]?$`)

// Retard : une version plus récente est publiée. Stalwart ne dit pas la
// sienne : jamais vrai.
func (e Etat) Retard() bool {
	return reVersion.MatchString(e.Version) && reVersion.MatchString(e.Derniere) && e.Version < e.Derniere
}

// MoisRetard : mois entre la version en place et la dernière publiée.
func (e Etat) MoisRetard() int {
	if !e.Retard() {
		return 0
	}
	a, errA := time.Parse("2006-01", e.Version[:7])
	b, errB := time.Parse("2006-01", e.Derniere[:7])
	if errA != nil || errB != nil {
		return 0
	}
	return (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
}
