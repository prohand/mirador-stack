// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"
)

// Nombres des graphiques (SPEC § 482), calculés à l'ouverture sur ce qui est
// déjà gardé. Une valeur par tranche de pas secondes depuis debut.

// Volume : messages d'une tranche.
type Volume struct {
	Recus, Envoyes, Internes int // ceux acceptés, ou encore en route
	Indesirables, Refuses    int // reçus ; Refuses : après lecture
}

// Volumes par tranche.
func (s *Suivi) Volumes(ctx context.Context, debut, fin, pas int64) ([]Volume, error) {
	out := make([]Volume, tranches(debut, fin, pas))
	err := s.lignes(ctx, func(scan func(...any) error) error {
		var i, n int
		var sens, etat string
		if err := scan(&i, &sens, &etat, &n); err != nil || i >= len(out) {
			return err
		}
		v := &out[i]
		switch {
		case sens == Envoye:
			v.Envoyes += n
		case sens == Interne:
			v.Internes += n
		case etat == Spam:
			v.Indesirables += n
		case etat == Rejete:
			v.Refuses += n
		default:
			v.Recus += n
		}
		return nil
	}, `SELECT (t - ?1) / ?3, sens, etat, count(*) FROM messages WHERE t >= ?1 AND t < ?2 GROUP BY 1, 2, 3`, debut, fin, pas)
	return out, err
}

func tranches(debut, fin, pas int64) int64 { return max(0, (fin-debut+pas-1)/pas) }

// Essais ratés de mots de passe, par tranche.
func (s *Suivi) Essais(ctx context.Context, debut, fin, pas int64) ([]int, error) {
	out := make([]int, tranches(debut, fin, pas))
	err := s.lignes(ctx, func(scan func(...any) error) error {
		var i, n int
		if err := scan(&i, &n); err != nil || i >= len(out) {
			return err
		}
		out[i] = n
		return nil
	}, `SELECT (t - ?1) / ?3, count(*) FROM echecs WHERE t >= ?1 AND t < ?2 GROUP BY 1`, debut, fin, pas)
	return out, err
}

// Delai de livraison vers l'extérieur, en secondes : la moitié des messages
// arrive avant Milieu, 95 % avant Haut. N à 0 : aucun envoi.
type Delai struct {
	N            int
	Milieu, Haut float64
}

// Delais par tranche.
func (s *Suivi) Delais(ctx context.Context, debut, fin, pas int64) ([]Delai, error) {
	par := make([][]float64, tranches(debut, fin, pas))
	err := s.lignes(ctx, func(scan func(...any) error) error {
		var i int
		var v float64
		if err := scan(&i, &v); err != nil || i >= len(par) {
			return err
		}
		par[i] = append(par[i], v)
		return nil
	}, `SELECT (m.t - ?1) / ?3, d.delai FROM messages m JOIN destinataires d ON d.message = m.id
		WHERE m.t >= ?1 AND m.t < ?2 AND m.sens = 'envoye' AND d.statut = 'sent' AND d.delai > 0 ORDER BY 1, 2`, debut, fin, pas)
	out := make([]Delai, len(par))
	for i, l := range par {
		if n := len(l); n > 0 { // déjà rangés
			out[i] = Delai{n, l[(n-1)/2], l[(n*95+99)/100-1]}
		}
	}
	return out, err
}

// Echange avec un domaine extérieur.
type Echange struct {
	Domaine        string
	Recus, Envoyes int
}

func (e Echange) Total() int { return e.Recus + e.Envoyes }

// Echanges : domaines avec qui vous écrivez le plus, sans les indésirables ni
// les refus. Un message à cinq personnes du même domaine compte une fois.
func (s *Suivi) Echanges(ctx context.Context, debut time.Time, limite int) (l []Echange, err error) {
	noms := slices.Collect(maps.Keys(s.domainesRetenus(ctx)))
	nous, err := json.Marshal(append([]string{}, noms...))
	if err != nil {
		return nil, err
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x Echange
		if err := scan(&x.Domaine, &x.Recus, &x.Envoyes); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT d, sum(r), sum(e) FROM (
			SELECT lower(substr(expediteur, instr(expediteur, '@') + 1)) AS d, count(*) AS r, 0 AS e FROM messages
				WHERE t >= ?1 AND sens = 'recu' AND etat = 'livre' AND instr(expediteur, '@') > 0 GROUP BY 1
			UNION ALL
			SELECT lower(substr(x.adresse, instr(x.adresse, '@') + 1)), 0, count(DISTINCT m.id) FROM messages m JOIN destinataires x ON x.message = m.id
				WHERE m.t >= ?1 AND m.sens = 'envoye' AND x.statut = 'sent' AND instr(x.adresse, '@') > 0 GROUP BY 1)
		WHERE d NOT IN (SELECT key FROM json_each(?2)) GROUP BY d ORDER BY sum(r) + sum(e) DESC, d LIMIT ?3`, debut.Unix(), string(nous), limite)
	return l, err
}
